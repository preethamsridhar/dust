package core

import "testing"

// LeadMagic, from its API docs: X-API-Key auth; finder misses and "unknown" checks are free.
func TestLeadMagic(t *testing.T) {
	person := map[string]string{"first_name": "Ada", "last_name": "Lovelace", "domain": "acme.example"}
	lk := map[string]string{"leadmagic": "lm_test"}
	const finder = "https://api.leadmagic.io/v1/people/email-finder"
	const mobile = "https://api.leadmagic.io/v1/people/mobile-finder"
	const validate = "https://api.leadmagic.io/v1/people/email-validation"

	t.Run("leadmagic > finds a verified work email by name and domain", func(t *testing.T) {
		f := newFake(lk, map[string][]reply{finder: ok(`{"email":"ada@acme.example","status":"valid","credits_consumed":1,"message":"Email was confidently found and verified."}`)})
		res := timedRun(t, "leadmagic", func() ProviderResult { return mustRun(t, f, "leadmagic", "work_email", person) })
		equal(t, res, result(map[string]string{"email": "ada@acme.example", "email_status": "valid"}, fp(90), 1))
		equal(t, f.calls[0].method, "POST")
		equal(t, f.calls[0].header.Get("X-API-Key"), "lm_test")
		equal(t, f.calls[0].body.Text(), `{"first_name":"Ada","last_name":"Lovelace","domain":"acme.example"}`)
	})
	t.Run("leadmagic > a miss, or a check that didn't finish, is free and leaves the cell for the next provider", func(t *testing.T) {
		for _, body := range []string{
			`{"email":null,"status":null,"credits_consumed":0,"message":"No email found for this person at this company."}`,
			`{"email":null,"status":"unknown","credits_consumed":0,"retryable":true,"message":"Verification did not finish."}`,
		} {
			f := newFake(lk, map[string][]reply{finder: ok(body)})
			equal(t, mustRun(t, f, "leadmagic", "work_email", person), result(noFields, nil, 0))
		}
	})
	t.Run("leadmagic > an email it couldn't verify is kept, at lower confidence", func(t *testing.T) {
		f := newFake(lk, map[string][]reply{finder: ok(`{"email":"ada@acme.example","status":"unknown","credits_consumed":1}`)})
		equal(t, mustRun(t, f, "leadmagic", "work_email", person), result(map[string]string{"email": "ada@acme.example", "email_status": "unknown"}, fp(50), 1))
	})
	t.Run("leadmagic > finds a mobile number from a LinkedIn profile", func(t *testing.T) {
		li := map[string]string{"linkedin_url": "https://www.linkedin.com/in/ada-lovelace"}
		hit := newFake(lk, map[string][]reply{mobile: ok(`{"profile_url":"linkedin.com/in/ada-lovelace","email":"ada@example.com","mobile_number":"+14155552671","credits_consumed":5,"message":"Phone number found"}`)})
		equal(t, mustRun(t, hit, "leadmagic", "phone_number", li), result(map[string]string{"phone": "+14155552671"}, nil, 5))
		equal(t, hit.calls[0].body.Text(), `{"profile_url":"https://www.linkedin.com/in/ada-lovelace"}`)
		miss := newFake(lk, map[string][]reply{mobile: ok(`{"profile_url":"linkedin.com/in/ada-lovelace","mobile_number":null,"credits_consumed":0,"message":"No mobile number found for this contact."}`)})
		equal(t, mustRun(t, miss, "leadmagic", "phone_number", li), result(noFields, nil, 0))
	})
	t.Run("leadmagic > verifies an email; unknown (catch-all) is left for the next verifier", func(t *testing.T) {
		in := map[string]string{"email": "ada@acme.example"}
		yes := newFake(lk, map[string][]reply{validate: ok(`{"email":"ada@acme.example","email_status":"valid","is_role_based":false,"credits_consumed":0.25,"message":"Email is valid."}`)})
		equal(t, mustRun(t, yes, "leadmagic", "verify_email", in), result(map[string]string{"status": "valid"}, fp(90), 0.25))
		equal(t, yes.calls[0].body.Text(), `{"email":"ada@acme.example"}`)
		no := newFake(lk, map[string][]reply{validate: ok(`{"email":"x@acme.example","email_status":"invalid","credits_consumed":0.25}`)})
		equal(t, mustRun(t, no, "leadmagic", "verify_email", in), result(map[string]string{"status": "invalid"}, fp(90), 0.25))
		unsure := newFake(lk, map[string][]reply{validate: ok(`{"email":"ada@acme.example","email_status":"unknown","credits_consumed":0,"message":"Unable to verify email status."}`)})
		equal(t, mustRun(t, unsure, "leadmagic", "verify_email", in), result(noFields, nil, 0))
	})
	t.Run("leadmagic > says when the key is rejected or the credits ran out", func(t *testing.T) {
		_, err := newFake(lk, map[string][]reply{finder: one(reply{status: 401, body: `{"status":401,"code":"invalid_api_key"}`})}).run("leadmagic", "work_email", person)
		wantErr(t, err, "API key rejected")
		_, err = newFake(lk, map[string][]reply{finder: one(reply{status: 402, body: `{"status":402,"code":"insufficient_credits"}`})}).run("leadmagic", "work_email", person)
		wantErr(t, err, "out of credits")
		_, err = newFake(nil, nil).run("leadmagic", "work_email", person)
		wantErr(t, err, "no API key configured")
	})
}

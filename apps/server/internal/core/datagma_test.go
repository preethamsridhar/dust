package core

import (
	"net/url"
	"testing"
)

// Datagma, from its API reference (datagmaapi.readme.io, Search Phone Numbers): GET
// api/ingress/v1/search with the key as apiId and the LinkedIn profile as username.
func TestDatagma(t *testing.T) {
	const search = "https://gateway.datagma.net/api/ingress/v1/search"
	dk := map[string]string{"datagma": "dg-key"}
	li := map[string]string{"linkedin_url": "https://www.linkedin.com/in/ada-lovelace"}

	t.Run("datagma > finds a mobile from a LinkedIn profile, international format, the credits it burned", func(t *testing.T) {
		f := newFake(dk, map[string][]reply{search: ok(`{"httpStatusCode":200,"personsCount":1,"creditBurn":30,"person":{"match":1,"phones":[
			{"type":"work_phone","country_code":44,"number":2071234567,"display":"020 7123 4567","display_international":"+44 20 7123 4567"},
			{"type":"mobile","country_code":44,"number":7700900123,"display":"07700 900123","display_international":"+44 7700 900123","linkedWhatsapp":true}]}}`)})
		res := timedRun(t, "datagma", func() ProviderResult { return mustRun(t, f, "datagma", "phone_number", li) })
		equal(t, res, result(map[string]string{"phone": "+44 7700 900123", "phone_type": "mobile"}, nil, 30))
		u, _ := url.Parse(f.calls[0].url)
		equal(t, []string{u.Query().Get("apiId"), u.Query().Get("username"), u.Query().Get("minimumMatch")}, []string{"dg-key", "https://www.linkedin.com/in/ada-lovelace", "1"})
	})
	t.Run("datagma > with no mobile, the first number; built from its parts when there's no display", func(t *testing.T) {
		f := newFake(dk, map[string][]reply{search: ok(`{"person":{"phones":[{"type":"landline","country_code":1,"number":5125550100}]}}`)})
		equal(t, mustRun(t, f, "datagma", "phone_number", li), result(map[string]string{"phone": "+15125550100", "phone_type": "landline"}, nil, 1))
	})
	t.Run("datagma > no phone is a miss, and free", func(t *testing.T) {
		for _, body := range []string{`{"httpStatusCode":200,"personsCount":0,"creditBurn":0}`, `{"person":{"phones":[]}}`} {
			f := newFake(dk, map[string][]reply{search: ok(body)})
			equal(t, mustRun(t, f, "datagma", "phone_number", li), missResult())
		}
	})
	t.Run("datagma > says when the key is rejected", func(t *testing.T) {
		_, err := newFake(dk, map[string][]reply{search: one(reply{status: 401, body: `{"code":16,"message":"invalid apiId","details":[]}`})}).run("datagma", "phone_number", li)
		wantErr(t, err, "API key rejected")
	})
}

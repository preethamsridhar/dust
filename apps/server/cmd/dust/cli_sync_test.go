package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCLISync(t *testing.T) {
	var lists atomic.Int32
	hubspot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/crm/properties/2026-09/contacts":
			_, _ = w.Write([]byte(`{"results":[{"name":"email","label":"Email","type":"string"},{"name":"firstname","label":"First Name","type":"string"}]}`))
		case "/crm/objects/2026-09/contacts":
			// A new contact turns up after the import.
			if lists.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"results":[{"id":"501","properties":{"email":"ada@acme.example","firstname":"Ada"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[{"id":"501","properties":{"email":"ada@acme.example","firstname":"Ada"}},{"id":"502","properties":{"email":"grace@globex.example","firstname":"Grace"}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer hubspot.Close()
	env, _ := serveDust(t, map[string]string{"HUBSPOT_ACCESS_TOKEN": "pat-test", "DUST_HUBSPOT_API_URL": hubspot.URL})
	if r := dust(env, "", "import-crm", "hubspot", "contacts", "--fields", "email,firstname"); r.code != 0 {
		t.Fatal(r.err)
	}

	r := dust(env, "", "sync", "HubSpot contacts", "--crm", "hubspot", "--object", "contacts", "--every", "daily", "--pull")
	testutil.Within(t, "dust sync (set up)", r.took, time.Second)
	if r.code != 0 || !strings.HasPrefix(r.out, "HubSpot contacts syncs with HubSpot contacts daily: pull. Next run ") {
		t.Fatal(r.code, r.out, r.err)
	}
	// Changing one setting keeps the rest.
	r = dust(env, "", "sync", "HubSpot contacts", "--every", "weekly")
	testutil.Within(t, "dust sync --every weekly", r.took, time.Second)
	if r.code != 0 || !strings.HasPrefix(r.out, "HubSpot contacts syncs with HubSpot contacts weekly: pull. Next run ") {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "sync", "HubSpot contacts", "--pull=false"); r.code != 1 || !strings.Contains(r.err, "Pick pull, push or both.") {
		t.Fatal(r.code, r.out, r.err)
	}
	r = dust(env, "", "sync", "HubSpot contacts", "--now")
	testutil.Within(t, "dust sync --now", r.took, time.Second)
	if r.code != 0 || strings.TrimSpace(r.out) != "Pulled 1 new HubSpot contact." {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "sync", "HubSpot contacts"); r.code != 0 || !strings.Contains(r.out, "Last run ") || !strings.Contains(r.out, "Pulled 1 new HubSpot contact.") {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "sync", "HubSpot contacts", "--off"); r.code != 0 || strings.TrimSpace(r.out) != "HubSpot contacts: CRM sync off." {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "sync", "HubSpot contacts"); r.code != 0 || strings.TrimSpace(r.out) != "HubSpot contacts has no CRM sync." {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "sync", "HubSpot contacts", "--crm", "hubspot", "--object", "contacts", "--every", "daily"); r.code != 1 || !strings.Contains(r.err, "Pick pull, push or both.") {
		t.Fatal(r.code, r.out, r.err)
	}
}

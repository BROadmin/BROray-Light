package lightapp

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMixedSubscription(t *testing.T) {
	lines := make([]string, 300)
	for i := range lines {
		lines[i] = fmt.Sprintf("vless://11111111-1111-4111-8111-111111111111@node-%d.example:443?security=none&type=tcp#Test", i+1)
	}
	complete := strings.Join(lines, "\r\n")
	for _, encoding := range []string{"text", "base64"} {
		for _, tc := range []struct{ name, link, reason string }{
			{"unsupported", "tuic://PRIVATE@secret.example:443?token=TOKEN", "неподдерживаемый протокол"},
			{"malformed", "vless://PRIVATE@secret.example:bad?token=TOKEN", "некорректная ссылка"},
		} {
			t.Run(encoding+"/"+tc.name, func(t *testing.T) {
				encode := func(body string) string {
					if encoding == "base64" {
						return base64.StdEncoding.EncodeToString([]byte(body))
					}
					return body
				}
				mixed := encode(strings.Replace(complete, lines[161], tc.link, 1))
				if _, err := parseProfiles([]byte(mixed), false); err == nil {
					t.Fatal("manual import was not strict")
				}
				var body atomic.Value
				body.Store(mixed)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body.Load().(string)) }))
				defer srv.Close()
				a, rt, _ := newTestApp(t)
				ctx := t.Context()
				if err := a.setSubscription(ctx, "", "fixture", srv.URL, 10, false); err != nil {
					t.Fatal(err)
				}
				id := a.state.Subscriptions[0].ID
				refresh := func() (any, error) {
					req := httptest.NewRequest(http.MethodPost, "/api/action", strings.NewReader(fmt.Sprintf("{\"kind\":\"subscription-refresh\",\"id\":%q}", id)))
					req.Header.Set("Content-Type", "application/json")
					return a.action(httptest.NewRecorder(), req)
				}
				check := func(s string) {
					t.Helper()
					for _, want := range []string{"299 из 300", "Пропущено 1", "строка 162", tc.reason} {
						if !strings.Contains(s, want) {
							t.Fatalf("missing %q in warning %q", want, s)
						}
					}
					for _, secret := range []string{"://", "PRIVATE", "TOKEN", "example", "11111111", srv.URL} {
						if strings.Contains(s, secret) {
							t.Fatal("sensitive diagnostic")
						}
					}
				}
				a.refreshDue(ctx)
				if len(a.state.Servers) != 0 || !a.state.Subscriptions[0].RefreshedAt.IsZero() {
					t.Fatal("partial auto-import")
				}
				check(a.view().SubscriptionWarnings[id])
				result, err := refresh()
				if err != nil || len(a.state.Servers) != 299 {
					t.Fatal(err, len(a.state.Servers))
				}
				check(fmt.Sprint(result))
				check(a.view().SubscriptionWarnings[id])
				if _, err = refresh(); err == nil {
					t.Fatal("replaced existing partial catalogue")
				}
				body.Store(encode(complete))
				if _, err = refresh(); err != nil || len(a.state.Servers) != 300 || a.view().SubscriptionWarnings[id] != "" {
					t.Fatal(err, len(a.state.Servers))
				}
				var active string
				for _, entry := range a.state.Servers {
					if entry.Profile.Address == "node-162.example" {
						active = entry.Profile.ID
					}
				}
				if active == "" {
					t.Fatal("repaired node missing")
				}
				if err := a.activate(ctx, active); err != nil {
					t.Fatal(err)
				}
				before, err := a.store.Load()
				if err != nil {
					t.Fatal(err)
				}
				body.Store(mixed)
				if _, err = refresh(); err == nil {
					t.Fatal("accepted incomplete update")
				} else {
					check(err.Error())
				}
				if err = a.refresh(ctx, id); err == nil {
					t.Fatal("accepted incomplete automatic update")
				}
				after, err := a.store.Load()
				if err != nil || !reflect.DeepEqual(before, after) || a.state.Active != active || rt.id != active || rt.stops != 0 || rt.starts != 1 {
					t.Fatal("changed saved state or runtime", err)
				}
				if err := a.setSubscription(ctx, id, "edited", srv.URL+"/new", 10, false); err != nil {
					t.Fatal(err)
				}
				if _, err = refresh(); err == nil || len(a.state.Servers) != 300 || a.state.Active != active || rt.stops != 0 {
					t.Fatal("URL edit bypassed protection")
				}
			})
		}
	}
}

func TestMixedListLimitsAndDiagnostics(t *testing.T) {
	for _, body := range []string{"bad://TOKEN\nvless://TOKEN", strings.Repeat("bad\n", 2048) + profile, profile + strings.Repeat(" ", importLimit), profile + "\n" + strings.Repeat("a", 65537)} {
		if _, err := parseList([]byte(body), true, &skippedLines{}); err == nil || strings.Contains(err.Error(), "TOKEN") {
			t.Fatal("expected safe rejection", err)
		}
	}
	var skipped skippedLines
	p, err := parseList([]byte("\n# header\n"+profile+"\n"+strings.Repeat("tuic://TOKEN\n", 25)), true, &skipped)
	if err != nil || len(p) != 1 || skipped.count != 25 || len(skipped.examples) != 8 || !strings.Contains(skipped.summary(1), "строка 4 ") {
		t.Fatal(err, skipped)
	}
}

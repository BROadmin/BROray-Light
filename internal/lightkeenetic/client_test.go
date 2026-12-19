package lightkeenetic

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testSOCKS = "127.0.0.1:2081"
const otherSOCKS = "127.0.0.1:2082"
const routerBase = "! $$$ Model: fixture\nsystem\n    hostname test\n!\ninterface Bridge0\n    ip address 192.168.1.1 255.255.255.0\n!\n"
const foreignProxy = "interface Proxy0\n    description Other\n    proxy protocol socks5\n    proxy upstream 192.168.1.10 2080\n    up\n!\n"

type fakeRouter struct {
	running, startup                string
	desc, upstream                  string
	name, base                      string
	writes                          []string
	failSave, on, refuseDescription bool
}

func (r *fakeRouter) run(_ context.Context, command string) (string, error) {
	switch command {
	case "show running-config":
		return r.running, nil
	case "more startup-config":
		return r.startup, nil
	case "show interface Bridge0":
		return "type: Bridge\naddress: 192.168.1.1\n", nil
	case "show interface " + r.name:
		connected := "yes"
		if !r.on {
			connected = "no"
		}
		return "type: Proxy\nlink: up\nstate: up\nconnected: " + connected + "\ndescription: " + r.desc + "\n", nil
	}
	r.writes = append(r.writes, command)
	if command == "system configuration save" {
		if r.failSave {
			return "", errors.New("simulated saving error")
		}
		r.startup = r.running
		return "", nil
	}
	if command == "no interface "+r.name {
		r.running = r.base
		return "", nil
	}
	words := strings.SplitN(command, " ", 3)
	if len(words) < 2 || words[0] != "interface" || strings.Contains(r.base, "interface "+words[1]+"\n") {
		return "", errors.New("unexpected command: " + command)
	}
	r.name = words[1]
	if len(words) == 2 {
		r.running = r.base + "interface " + r.name + "\n    security-level private\n    down\n!\n"
		return "", nil
	}
	if !strings.Contains(r.running, "interface "+r.name+"\n") {
		return "", errors.New("exit status 122: interface missing")
	}
	value := words[2]
	if desc, ok := strings.CutPrefix(value, "description "); ok {
		if r.refuseDescription {
			return "error: description", nil
		}
		r.desc = desc
		r.running = r.base + "interface " + r.name + "\n    description " + desc + "\n    down\n!\n"
	}
	if upstream, ok := strings.CutPrefix(value, "proxy upstream "); ok {
		r.upstream = upstream
	}
	if value == "up" || strings.HasPrefix(value, "proxy upstream ") && r.startup != r.base {
		r.running = r.base + "interface " + r.name + "\n    description " + r.desc +
			"\n    security-level public\n    ip global 4100\n    proxy protocol socks5\n    proxy upstream " + r.upstream +
			"\n    proxy connect via ISP\n    up\n!\n"
	}
	return "", nil
}

func fixture(t *testing.T) (*Client, *fakeRouter) {
	t.Helper()
	client := New(t.TempDir())
	router := &fakeRouter{base: routerBase + foreignProxy, running: routerBase + foreignProxy, startup: routerBase + foreignProxy, on: true}
	client.run, client.settle = router.run, 0
	return client, router
}

func TestCreateUsesFreeNameAndRetainsIdentityWhenEndpointChanges(t *testing.T) {
	c, router := fixture(t)
	ctx := context.Background()
	if err := c.Ensure(ctx, testSOCKS); err != nil {
		t.Fatal(err)
	}
	receipt, err := c.load()
	if err != nil || receipt == nil || receipt.Name != "Proxy1" || receipt.Phase != managed {
		t.Fatalf("receipt = %#v, %v", receipt, err)
	}
	if err := c.Ready(ctx, testSOCKS); err != nil {
		t.Fatal(err)
	}
	router.on = false
	if err := c.Ready(ctx, testSOCKS); !errors.Is(err, ErrNotReady) {
		t.Fatalf("disconnected interface passed: %v", err)
	}
	router.on = true
	router.writes = nil
	if err := c.Ensure(ctx, otherSOCKS); err != nil {
		t.Fatal(err)
	}
	if err := c.Ready(ctx, otherSOCKS); err != nil {
		t.Fatal(err)
	}
	after, err := c.load()
	if err != nil || receipt.Description != after.Description || receipt.Name != after.Name {
		t.Fatalf("changed ownership: %#v, %v", after, err)
	}
	if !slices.Equal(router.writes, []string{"interface Proxy1 proxy upstream 127.0.0.1 2082", "interface Proxy1 proxy connect", "system configuration save"}) {
		t.Fatalf("unexpected writes: %v", router.writes)
	}
	if !strings.Contains(router.running, foreignProxy) || !strings.Contains(router.startup, foreignProxy) {
		t.Fatal("foreign proxy changed")
	}
}

func TestCleanupRetainsProofOnSaveFailureAndRetriesWithoutReissuingDelete(t *testing.T) {
	c, router := fixture(t)
	ctx := context.Background()
	if err := c.Ensure(ctx, testSOCKS); err != nil {
		t.Fatal(err)
	}
	router.failSave = true
	if err := c.Cleanup(ctx); err == nil {
		t.Fatal("cleanup ignored save failure")
	}
	got, err := c.load()
	if err != nil || got == nil || got.Phase != cleaning {
		t.Fatalf("lost cleanup proof: %#v, %v", got, err)
	}
	router.failSave = false
	router.writes = nil
	if err := c.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(router.writes, []string{"system configuration save"}) ||
		router.running != routerBase+foreignProxy || router.startup != router.running {
		t.Fatalf("wrong retry: %v", router.writes)
	}
	if _, err := os.Stat(filepath.Join(c.stateDir, receiptFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleanup did not remove receipt: %v", err)
	}
}

func TestRefusesForeignInterfaceChangeRouteReferenceAndUnsavedEdits(t *testing.T) {
	for _, test := range []struct {
		name   string
		modify func(*fakeRouter)
		want   error
	}{
		{"additional binding", func(r *fakeRouter) {
			r.running = strings.Replace(r.running, "    proxy connect via ISP\n", "    proxy connect via ISP\n    proxy connect via ISP2\n", 1)
		}, ErrOwnership},
		{"external route", func(r *fakeRouter) {
			r.running += "ip route 192.0.2.0/24 Proxy1\n"
			r.startup = r.running
		}, ErrOwnership},
		{"unsaved change", func(r *fakeRouter) {
			r.running = strings.Replace(r.running, "hostname test", "hostname edited", 1)
		}, errUnsaved},
		{"replaced description", func(r *fakeRouter) {
			r.running = strings.Replace(r.running, r.desc, "Foreign", 1)
		}, ErrOwnership},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, router := fixture(t)
			ctx := context.Background()
			if err := c.Ensure(ctx, testSOCKS); err != nil {
				t.Fatal(err)
			}
			test.modify(router)
			router.writes = nil
			if err := c.Cleanup(ctx); !errors.Is(err, test.want) {
				t.Fatalf("cleanup err = %v, want %v", err, test.want)
			}
			if len(router.writes) != 0 {
				t.Fatalf("foreign state was written: %v", router.writes)
			}
			if r, err := c.load(); err != nil || r == nil {
				t.Fatalf("lost evidence: %#v, %v", r, err)
			}
		})
	}
}

func TestCreateRetainsProofWhenSaveFails(t *testing.T) {
	c, router := fixture(t)
	ctx := context.Background()
	router.failSave = true
	if err := c.Ensure(ctx, testSOCKS); err == nil {
		t.Fatal("expected save failure")
	}
	before, err := c.load()
	if err != nil || before == nil || before.Phase != creating {
		t.Fatalf("lost creation proof: %#v, %v", before, err)
	}
	router.failSave = false
	if err := c.Ensure(ctx, testSOCKS); err != nil {
		t.Fatal(err)
	}
	after, err := c.load()
	if err != nil || after == nil || after.Phase != managed || before.Description != after.Description {
		t.Fatalf("ownership changed after retry: %#v, %v", after, err)
	}
}

func TestCreateAbsentProxyBeforeDescription(t *testing.T) {
	for _, retry := range []bool{false, true} {
		c, router := fixture(t)
		router.base, router.running, router.startup = routerBase, routerBase, routerBase
		if retry {
			endpoint, _ := socksEndpoint(testSOCKS)
			r, err := newReceipt("Proxy0", endpoint)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.store(r); err != nil {
				t.Fatal(err)
			}
			router.desc = r.Description
		}
		want := router.desc
		if err := c.Ensure(t.Context(), testSOCKS); err != nil {
			t.Fatal(err)
		}
		if len(router.writes) < 2 || router.writes[0] != "interface Proxy0" ||
			router.writes[1] != "interface Proxy0 description "+router.desc || (retry && router.desc != want) {
			t.Fatalf("unexpected creation or changed identity: %v", router.writes)
		}
		router.writes = nil
		if err := c.Ensure(t.Context(), testSOCKS); err != nil || len(router.writes) != 0 {
			t.Fatalf("managed interface was recreated: %v, %v", err, router.writes)
		}
	}
}

func TestInterruptedBeforeDescriptionCannotClaimOrDelete(t *testing.T) {
	c, router := fixture(t)
	router.refuseDescription = true
	if err := c.Ensure(t.Context(), testSOCKS); err == nil {
		t.Fatal("ignored refusal")
	}
	if len(router.writes) != 2 || router.writes[0] != "interface Proxy1" || router.startup != router.base {
		t.Fatal(router.writes)
	}
	router.writes = nil
	router.refuseDescription = false
	c = New(c.stateDir)
	c.run, c.settle = router.run, 0
	if err := c.Ensure(t.Context(), testSOCKS); !errors.Is(err, ErrOwnership) {
		t.Fatal(err)
	}
	if err := c.Cleanup(t.Context()); !errors.Is(err, ErrOwnership) || len(router.writes) != 0 {
		t.Fatal(err, router.writes)
	}
	// Once the unmarked block is gone we can retry with the pending receipt.
	router.running = router.base
	if err := c.Ensure(t.Context(), testSOCKS); err != nil {
		t.Fatal(err)
	}
}

func TestCreationRechecksOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, after string
		modify      func(*fakeRouter)
	}{
		{"missing", "interface Proxy1", func(r *fakeRouter) { r.running = r.base }},
		{"startup race", "interface Proxy1", func(r *fakeRouter) { r.startup = r.running }},
		{"foreign description", "interface Proxy1", func(r *fakeRouter) { r.running = strings.Replace(r.running, "    down", "    description Other", 1) }},
		{"foreign settings", "interface Proxy1", func(r *fakeRouter) {
			r.running = strings.Replace(r.running, "    down", "    proxy protocol socks5", 1)
		}},
		{"unsaved", "interface Proxy1", func(r *fakeRouter) { r.running += "system\n    hostname changed\n!\n" }},
		{"external reference", "interface Proxy1", func(r *fakeRouter) { r.running += "ip route 192.0.2.0/24 Proxy1\n" }},
		{"lost marker", "interface Proxy1 description ", func(r *fakeRouter) { r.running = strings.Replace(r.running, r.desc, "Other", 1) }},
		{"reference before save", "interface Proxy1 up", func(r *fakeRouter) {
			r.running += "ip route 192.0.2.0/24 Proxy1\n"
			r.startup += "ip route 192.0.2.0/24 Proxy1\n"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := fixture(t)
			var stop int
			c.run = func(ctx context.Context, cmd string) (string, error) {
				reply, err := r.run(ctx, cmd)
				if cmd == tc.after || strings.HasSuffix(tc.after, " ") && strings.HasPrefix(cmd, tc.after) {
					tc.modify(r)
					stop = len(r.writes)
				}
				return reply, err
			}
			if err := c.Ensure(t.Context(), testSOCKS); err == nil || stop == 0 || len(r.writes) != stop {
				t.Fatal(err, r.writes)
			}
		})
	}
}

func TestInterruptedAfterMarker(t *testing.T) {
	for _, action := range []string{"resume", "cancel", "foreign route", "replaced", "other edits"} {
		t.Run(action, func(t *testing.T) {
			c, r := fixture(t)
			c.run = func(ctx context.Context, cmd string) (string, error) {
				if cmd == "interface Proxy1 proxy protocol socks5" {
					return "", errors.New("interrupted")
				}
				return r.run(ctx, cmd)
			}
			if err := c.Ensure(t.Context(), testSOCKS); err == nil || r.startup != r.base || r.desc == "" {
				t.Fatal(err, r.writes)
			}
			nonce := r.desc
			r.writes = nil
			c = New(c.stateDir)
			c.run, c.settle = r.run, 0
			switch action {
			case "resume":
				if err := c.Ensure(t.Context(), testSOCKS); err != nil || len(r.writes) == 0 || r.writes[0] != "interface Proxy1 proxy protocol socks5" || r.desc != nonce {
					t.Fatal(err, r.writes)
				}
				return
			case "cancel":
				if err := c.Cleanup(t.Context()); err != nil || !slices.Equal(r.writes, []string{"no interface Proxy1"}) || r.running != r.base || r.startup != r.base {
					t.Fatal(err, r.writes)
				}
				if receipt, err := c.load(); err != nil || receipt != nil {
					t.Fatal(receipt, err)
				}
				return
			case "foreign route":
				r.running += "ip route 192.0.2.0/24 Proxy1\n"
				r.startup += "ip route 192.0.2.0/24 Proxy1\n"
			case "replaced":
				r.running = strings.Replace(r.running, r.desc, "Other", 1)
			case "other edits":
				r.running += "system\n    hostname changed\n!\n"
			}
			if err := c.Ensure(t.Context(), testSOCKS); err == nil {
				t.Fatal("unexpected success")
			}
			if err := c.Cleanup(t.Context()); err == nil || len(r.writes) != 0 {
				t.Fatal(err, r.writes)
			}
		})
	}
}

func TestCreateNameRaceAndStartupReservation(t *testing.T) {
	sn := snapshots{{"interface Proxy0", "!"}, {"ip route 192.0.2.0/24 Proxy1"}}
	if name, err := freeName(sn); err != nil || name != "Proxy2" {
		t.Fatal(name, err)
	}
	c, r := fixture(t)
	reads := 0
	c.run = func(ctx context.Context, cmd string) (string, error) {
		if cmd == "show running-config" {
			reads++
			if reads == 2 {
				r.running += "interface Proxy1\n!\n"
				r.startup = r.running
			}
		}
		return r.run(ctx, cmd)
	}
	for i := 0; i < 2; i++ {
		if err := c.Ensure(t.Context(), testSOCKS); !errors.Is(err, ErrOwnership) || len(r.writes) != 0 {
			t.Fatal(err, r.writes)
		}
	}
}

func TestCreateRefusesAlreadyExistingReply(t *testing.T) {
	c, r := fixture(t)
	c.run = func(ctx context.Context, cmd string) (string, error) {
		reply, err := r.run(ctx, cmd)
		if cmd == "interface Proxy1" {
			return "interface already exists", nil
		}
		return reply, err
	}
	if err := c.Ensure(t.Context(), testSOCKS); err == nil || !slices.Equal(r.writes, []string{"interface Proxy1"}) {
		t.Fatal(err, r.writes)
	}
}

func TestAsyncConfigurationSave(t *testing.T) {
	c, r := fixture(t)
	var old string
	var pending, saves int
	c.run = func(ctx context.Context, cmd string) (string, error) {
		if cmd == "more startup-config" && pending > 0 {
			pending--
			return old, nil
		}
		if cmd == "system configuration save" {
			old = r.startup
			pending = 2
			saves++
		}
		return r.run(ctx, cmd)
	}
	if err := c.Ensure(t.Context(), testSOCKS); err != nil {
		t.Fatal("create", err)
	}
	if err := c.Ensure(t.Context(), otherSOCKS); err != nil {
		t.Fatal("change", err)
	}
	if err := c.Cleanup(t.Context()); err != nil {
		t.Fatal("cleanup", err)
	}
	if saves != 3 || pending != 0 || r.running != r.base || r.startup != r.base {
		t.Fatal("unexpected writes", r.writes)
	}
}

func TestAsyncSaveStopsOnConflictOrTimeout(t *testing.T) {
	for _, tc := range []string{"running", "startup", "timeout", "cancel"} {
		t.Run(tc, func(t *testing.T) {
			c, r := fixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			saved, reads := false, 0
			c.run = func(ctx context.Context, cmd string) (string, error) {
				if cmd == "system configuration save" {
					if saved {
						t.Fatal("repeated save")
					}
					saved = true
					return "", nil
				}
				if saved && cmd == "more startup-config" {
					reads++
					if tc == "cancel" {
						cancel()
					}
					if tc == "startup" {
						return r.base + "interface Proxy1\n    description Other\n!\n", nil
					}
				}
				if saved && cmd == "show running-config" && tc == "running" {
					return r.running + "ip route 192.0.2.0/24 Proxy1\n", nil
				}
				return r.run(ctx, cmd)
			}
			err := c.Ensure(ctx, testSOCKS)
			want := ErrOwnership
			if tc == "timeout" {
				want = errPending
			}
			if tc == "cancel" {
				want = context.Canceled
			}
			if !errors.Is(err, want) || reads < 1 || tc != "timeout" && reads != 1 {
				t.Fatal(err, reads)
			}
			receipt, err := c.load()
			if err != nil || receipt == nil || receipt.Phase != creating {
				t.Fatal("receipt lost", err)
			}
		})
	}
}

func TestReadySeparatesInterfaceAndSummaryLink(t *testing.T) {
	c, r := fixture(t)
	if err := c.Ensure(t.Context(), testSOCKS); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		link, summary string
		ready         bool
	}{
		{"             link: up\n", "running", true},
		{"             link: down\n", "up", false},
		{"", "up", false},
		{"             link: up\n             link: down\n", "running", false},
	} {
		c.run = func(ctx context.Context, cmd string) (string, error) {
			if cmd == "show interface Proxy1" {
				return "               id: Proxy1\n             type: Proxy\n      description: " + r.desc + "\n" + tc.link +
					"        connected: yes\n            state: up\n          summary:\n                layer:\n                     link: " + tc.summary + "\n", nil
			}
			return r.run(ctx, cmd)
		}
		if err := c.Ready(t.Context(), testSOCKS); (err == nil) != tc.ready {
			t.Fatalf("root %q, summary %q, readiness %v", tc.link, tc.summary, err)
		}
	}
}

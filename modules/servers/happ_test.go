package servers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func savedProfile(t *testing.T, link string) Server {
	t.Helper()
	p, err := ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var saved Server
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.URI != link || !reflect.DeepEqual(Outbound(saved), Outbound(p)) {
		t.Fatal("profile changed on save")
	}
	return saved
}

func TestHysteriaHopAndGecko(t *testing.T) {
	const base = "hy2://abc%40123@[2001:db8::1]:443"
	const gecko = "obfs=gecko&obfs-password=pw"
	for _, spec := range []string{
		",20000-20007/?", "?ports=443,20000-20007&", "?mport=443%2C20000-20007&",
	} {
		s := savedProfile(t, base+spec+gecko+"&mportHopInt=17&minPacketSize=256&maxPacketSize=1300#Node")
		if s.Address != "2001:db8::1" || s.Port != 443 || s.Auth != "abc@123" || s.Name != "Node" {
			t.Fatal("authority or fragment changed")
		}
		udp := streamSettings(s)["finalmask"].(map[string]any)["udp"]
		want := []any{
			map[string]any{"type": "salamander", "settings": map[string]any{"password": "pw", "packetSize": "256-1300"}},
			map[string]any{"type": "udphop", "settings": map[string]any{"mode": "intervalremote", "interval": 17, "remotePorts": "443,20000-20007"}},
		}
		if !reflect.DeepEqual(udp, want) {
			t.Errorf("unexpected final mask: %v", udp)
		}
	}
	const old = base + "?mport=20000-20007&" + gecko
	before := savedProfile(t, old)
	after := savedProfile(t, old+"&mportHopInt=30&minPacketSize=512&maxPacketSize=1200")
	if after.Port != 443 || after.Hysteria.Ports != "20000-20007" || !reflect.DeepEqual(Outbound(before), Outbound(after)) {
		t.Fatal("explicit defaults changed 3.5.10 outbound")
	}
}

func TestHysteriaRejectBadOptions(t *testing.T) {
	const base = "hy2://pw@node.example:443"
	const gecko = "?obfs=gecko&obfs-password=pw&"
	for _, suffix := range []string{
		",2000-1000", ",0", ",65536", ",1?ports=443,2", "?ports=1&mport=1",
		"?ports=500,,600", "?mport=1,bad", "?mport=42%xy", "?ports=" + strings.Repeat("1,", 128) + "1",
		"?mportHopInt=17", ",1?mportHopInt=4", ",1?mportHopInt=2147483648", ",1?mportHopInt=17&mportHopInt=17",
		"?minPacketSize=500", gecko + "minPacketSize=0", gecko + "maxPacketSize=2049", gecko + "minPacketSize=1201",
		gecko + "maxPacketSize=100", gecko + "minPacketSize=1&minPacketSize=1",
	} {
		if _, err := ParseLink(base + suffix); err == nil {
			t.Errorf("accepted %q", suffix)
		}
	}
}

func TestTrojanWSHeartbeat(t *testing.T) {
	const base = "trojan://pw@node.example:443?type="
	for _, suffix := range []string{"ws", "ws&heartbeatPeriod=0", "ws&heartbeatPeriod=4294967295"} {
		s := savedProfile(t, base+suffix)
		ws := streamSettings(s)["wsSettings"].(map[string]any)
		_, expected, present := strings.Cut(suffix, "=")
		v, exists := ws["heartbeatPeriod"]
		raw, err := json.Marshal(v)
		if err != nil || exists != present || exists && string(raw) != expected {
			t.Fatalf("unexpected heartbeat: %s %v", suffix, ws)
		}
	}
	for _, suffix := range []string{"raw&heartbeatPeriod=1", "ws&heartbeatPeriod=", "ws&heartbeatPeriod=-1", "ws&heartbeatPeriod=4294967296", "ws&heartbeatPeriod=1&heartbeatPeriod=1"} {
		if _, err := ParseLink(base + suffix); err == nil {
			t.Errorf("accepted %q", suffix)
		}
	}
}

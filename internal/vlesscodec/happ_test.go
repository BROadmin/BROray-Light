package vlesscodec

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const happBase = "vless://11111111-2222-4333-8444-555555555555@node.example:443?encryption=none"

func TestWebSocketHeartbeatPeriod(t *testing.T) {
	const ws = happBase + "&type=ws&path=%2Fnode"
	options := "&streamOptions=" + url.QueryEscape(`{"wsSettings":{"heartbeatPeriod":15,"headers":{"X-Test":"ok"}}}`)
	for _, seconds := range []string{"0", "15", "4294967295"} {
		_, stream, err := Parse(ws + "&heartbeatPeriod=" + seconds)
		if err != nil {
			t.Fatal(err)
		}
		if get(stream, "wsSettings", "heartbeatPeriod") != json.Number(seconds) ||
			get(stream, "wsSettings", "path") != "/node" {
			t.Fatalf("incorrect settings for period %s: %v", seconds, stream)
		}
	}
	_, legacy, err := Parse(ws + options)
	if err != nil {
		t.Fatal(err)
	}
	_, merged, err := Parse(ws + options + "&heartbeatPeriod=15")
	if err != nil || !reflect.DeepEqual(legacy, merged) {
		t.Fatalf("matching heartbeat changed legacy settings: %v, %v", merged, err)
	}
	for _, invalid := range []string{
		"&type=tcp&heartbeatPeriod=5", "&type=httpupgrade&heartbeatPeriod=5",
		"&type=ws&heartbeatPeriod=", "&type=ws&heartbeatPeriod=-1", "&type=ws&heartbeatPeriod=1.5",
		"&type=ws&heartbeatPeriod=4294967296", "&type=ws&heartbeatPeriod=5&heartbeatPeriod=5",
		"&type=ws&heartbeatPeriod=5" + options,
	} {
		if _, _, err := Parse(happBase + invalid); err == nil {
			t.Errorf("accepted invalid heartbeat: %s", invalid)
		}
	}
}

func TestHappFragment(t *testing.T) {
	const node = happBase + "#Node"
	_, plain, err := Parse(node)
	if err != nil {
		t.Fatal(err)
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		link := node + "?serverDescription=" + url.PathEscape(enc.EncodeToString([]byte("Тестовый узел · 🌐")))
		record, stream, err := Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		if record["name"] != "Node" || record["uri"] != link || !reflect.DeepEqual(stream, plain) {
			t.Error("description changed the name, original URI or Xray settings")
		}
	}
	record, _, err := Parse(node + "?ordinary")
	if err != nil || record["name"] != "Node?ordinary" {
		t.Fatal("ordinary question mark in a name was lost", err)
	}
	for _, bad := range []string{"!", "AA", "_w", "Qw&serverDescription=Qw", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 4097)))} {
		if _, _, err := Parse(node + "?serverDescription=" + bad); err == nil {
			t.Error("accepted invalid description")
		}
	}
}

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// What counts as a difference that matters, and what is only shown or
// counted.
func TestCompare(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	names := map[string]string{a: "Film.A", b: "Film.B"}
	d := &diff{key: map[string]string{"list": "hash"}, names: names, inBoth: func(h string) bool { return h == a }}
	d.compare("", decode(t, `{
		"missing": 1, "number": 1, "same": "x", "other": "q", "dlspeed": 100, "nothing": null,
		"magnet": "magnet:?xt=urn:btih:`+a+`&dn=A&xl=5&tr=http%3A%2F%2Ft",
		"list": [{"hash": "`+a+`", "state": "uploading"}],
		"hashes": ["`+b+`", "`+a+`"]
	}`), decode(t, `{
		"number": "1", "same": "x", "other": "u", "dlspeed": 5, "nothing": 3, "extra": true,
		"magnet": "magnet:?xt=urn:btih:`+a+`&dn=A&tr=http%3A%2F%2Ft&xl=5",
		"list": [{"hash": "`+a+`", "state": "stalledUP"}],
		"hashes": ["`+a+`"]
	}`))

	if want := []string{"missing: Umbra leaves it out", "number: qBittorrent gives a number, Umbra text"}; strings.Join(d.matter, "|") != strings.Join(want, "|") {
		t.Errorf("matter %q, want %q", d.matter, want)
	}
	values := strings.Join(d.values, "|")
	for _, want := range []string{`other: qBittorrent "q", Umbra "u"`, "nothing: qBittorrent null, Umbra 3", `list[Film.A].state: qBittorrent "uploading", Umbra "stalledUP"`} {
		if !strings.Contains(values, want) {
			t.Errorf("values %q lack %q", d.values, want)
		}
	}
	if strings.Contains(values, "magnet") {
		t.Errorf("magnet links with the same parameters in another order: %q", d.values)
	}
	if strings.Contains(values, "hashes") {
		t.Errorf("hash lists differ only in torrents not in both, and order: %q", d.values)
	}
	if d.timing != 1 || d.extra != 1 {
		t.Errorf("timing %d, extra %d, want 1 and 1", d.timing, d.extra)
	}
}

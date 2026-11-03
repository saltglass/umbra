package qbt

import (
	"reflect"
	"strings"
)

// A torrent's fields by their JSON names, for sorting by name and for
// sync/maindata, which sends only the fields that changed.

var torrentFields = func() map[string]int {
	m := map[string]int{}
	t := reflect.TypeFor[torrent]()
	for i := range t.NumField() {
		name, opts, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if opts == "" { // files and trackers (omitempty) aren't in the list's fields
			m[name] = i
		}
	}
	return m
}()

// fieldGetter returns a function reading the field named key, or nil.
func fieldGetter(key string) func(torrent) any {
	i, ok := torrentFields[key]
	if !ok {
		return nil
	}
	return func(t torrent) any { return reflect.ValueOf(t).Field(i).Interface() }
}

// less orders two values of one field: numbers, text (case-blind, as
// qBittorrent sorts names) or false before true.
func less(a, b any) bool {
	switch x := a.(type) {
	case int64:
		return x < b.(int64)
	case int:
		return x < b.(int)
	case float64:
		return x < b.(float64)
	case string:
		return strings.ToLower(x) < strings.ToLower(b.(string))
	case bool:
		return !x && b.(bool)
	}
	return false
}

// changed is the fields of now that differ from before, by JSON name.
func changed(before, now torrent) map[string]any {
	out := map[string]any{}
	b, n := reflect.ValueOf(before), reflect.ValueOf(now)
	for name, i := range torrentFields {
		if nv := n.Field(i).Interface(); b.Field(i).Interface() != nv {
			out[name] = nv
		}
	}
	return out
}

// asMap is all of t's list fields by JSON name.
func asMap(t torrent) map[string]any {
	out := make(map[string]any, len(torrentFields))
	v := reflect.ValueOf(t)
	for name, i := range torrentFields {
		out[name] = v.Field(i).Interface()
	}
	return out
}

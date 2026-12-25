package main

import (
	"reflect"
	"testing"
)

func TestParseCPUList(t *testing.T) {
	valid := map[string]string{
		"":            "-", // no filter
		"  ":          "-",
		"0":           "0",
		"12-14,0":     "0,12-14",
		" 0-3 , 8 ":   "0-3,8",
		"0-3,8,10-11": "0-3,8,10-11",
		"0-7:1/2":     "0,2,4,6",
		"2,2,1-3":     "1-3",
	}
	for in, want := range valid {
		got, err := parseCPUList(in)
		if err != nil {
			t.Errorf("parseCPUList(%q): unexpected error %v", in, err)
			continue
		}
		if got.String() != want {
			t.Errorf("parseCPUList(%q) = %s, want %s", in, got, want)
		}
	}

	// A typo must be reported, not turned into "show every CPU".
	for _, in := range []string{"abc", "0,x", "1-", "-3", "7-4", "0-3,", "0;1", "cpu0", "0-99999999999"} {
		if got, err := parseCPUList(in); err == nil {
			t.Errorf("parseCPUList(%q) = %s, want an error", in, got)
		}
	}
}

func TestParseFilter(t *testing.T) {
	if got := parseFilter(""); got != nil {
		t.Errorf("empty filter = %v, want nil", got)
	}
	if got := parseFilter(" , "); len(got) != 0 {
		t.Errorf("blank filter = %v", got)
	}
	want := map[string]bool{"ice": true, "i40e": true, "nvme-queue": true}
	if got := parseFilter(" ICE, i40e ,,nvme-queue"); !reflect.DeepEqual(got, want) {
		t.Errorf("parseFilter = %v, want %v", got, want)
	}
}

func TestValidView(t *testing.T) {
	for _, v := range []string{"all", "category", "core", "irq", "ipi", "isolation", "isol"} {
		if !validView(v) {
			t.Errorf("validView(%q) = false", v)
		}
	}
	for _, v := range []string{"", "cores", "ALL", "cpu"} {
		if validView(v) {
			t.Errorf("validView(%q) = true", v)
		}
	}
}

func TestResolveWidth(t *testing.T) {
	if got := resolveWidth(77); got != 77 {
		t.Errorf("explicit width: got %d", got)
	}
	if ttyWidth() > 0 {
		t.Skip("stdout is a terminal; the fallbacks below are not reached")
	}
	t.Setenv("COLUMNS", "200")
	if got := resolveWidth(0); got != 200 {
		t.Errorf("COLUMNS=200: got %d", got)
	}
	for _, bad := range []string{"", "wide", "0", "-5"} {
		t.Setenv("COLUMNS", bad)
		if got := resolveWidth(0); got != 120 {
			t.Errorf("COLUMNS=%q: got %d, want the default 120", bad, got)
		}
	}
}

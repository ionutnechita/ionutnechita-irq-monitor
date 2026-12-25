package cpuset

import (
	"reflect"
	"testing"
)

func TestParseList(t *testing.T) {
	cases := []struct {
		in   string
		want []int
	}{
		{"", nil},
		{"-1", nil},
		{"\n", nil},
		{"0", []int{0}},
		{"0-3", []int{0, 1, 2, 3}},
		{"0-3,8,10-11", []int{0, 1, 2, 3, 8, 10, 11}},
		{" 0-1 , 4 \n", []int{0, 1, 4}},
		{"12-14,0", []int{0, 12, 13, 14}},
		{"3,1,2,2,1-2", []int{1, 2, 3}},
		{"5-5", []int{5}},
		{"0,,2", []int{0, 2}},
		// Malformed parts are dropped, valid ones kept.
		{"abc", nil},
		{"0,x,2", []int{0, 2}},
		{"1-", nil},
		{"-3", nil},
		{"1-2-3", nil},
		{"auto", nil},
		// A reversed range selects nothing rather than everything.
		{"7-4", nil},
		// Grouped ranges, as accepted by the kernel for isolcpus= and friends.
		{"0-7:1/2", []int{0, 2, 4, 6}},
		{"0-15:2/8", []int{0, 1, 8, 9}},
		{"1-6:2/3,9", []int{1, 2, 4, 5, 9}},
		{"0-3:2/2", []int{0, 1, 2, 3}},
		{"0-3:4/2", nil},
		{"0-7:0/2", nil},
		{"0-7:1/0", nil},
		{"0-7:1", nil},
		{"0-7:a/b", nil},
		// Out-of-range ids are dropped instead of being expanded.
		{"0-99999999999", nil},
		{"70000", nil},
		{"65535", []int{65535}},
		{"2,0-99999999999", []int{2}},
	}
	for _, c := range cases {
		got := ParseList(c.in).Slice()
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseList(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseMask(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "-"},
		{"0", "-"},
		{"1", "0"},
		{"3f", "0-5"},
		{"000000ff", "0-7"},
		{"FF", "0-7"},
		{"00000000,000000ff", "0-7"},
		{"00000001,00000000", "32"},
		{"0000ffff,ffffffff", "0-47"},
		{"ff000000,00000000,00000003", "0-1,88-95"},
		{"80000000", "31"},
		{"3f\n", "0-5"},
		{"zz", "-"},
	}
	for _, c := range cases {
		if got := ParseMask(c.in).String(); got != c.want {
			t.Errorf("ParseMask(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestString(t *testing.T) {
	cases := []struct {
		cpus []int
		want string
	}{
		{nil, "-"},
		{[]int{0}, "0"},
		{[]int{0, 1}, "0-1"},
		{[]int{0, 1, 2, 3, 12, 13, 14}, "0-3,12-14"},
		{[]int{0, 2, 4}, "0,2,4"},
		{[]int{11, 10, 8, 3, 2, 1, 0}, "0-3,8,10-11"},
	}
	for _, c := range cases {
		s := New()
		for _, cpu := range c.cpus {
			s.Add(cpu)
		}
		if got := s.String(); got != c.want {
			t.Errorf("String(%v) = %q, want %q", c.cpus, got, c.want)
		}
	}
}

// String and ParseList are inverses for any non-empty set.
func TestStringRoundTrip(t *testing.T) {
	for _, in := range []string{"0", "0-3", "0-3,8,10-11", "0-35,72-107", "1,3,5,7"} {
		if got := ParseList(in).String(); got != in {
			t.Errorf("ParseList(%q).String() = %q", in, got)
		}
	}
}

func TestSetOperations(t *testing.T) {
	a := ParseList("0-5")
	b := ParseList("4-7")

	if got := a.Union(b).String(); got != "0-7" {
		t.Errorf("Union = %s", got)
	}
	if got := a.Intersect(b).String(); got != "4-5" {
		t.Errorf("Intersect = %s", got)
	}
	if got := a.Sub(b).String(); got != "0-3" {
		t.Errorf("Sub = %s", got)
	}
	if got := b.Sub(a).String(); got != "6-7" {
		t.Errorf("Sub reversed = %s", got)
	}
	// Operations return new sets and leave the operands alone.
	if a.String() != "0-5" || b.String() != "4-7" {
		t.Errorf("operands changed: %s, %s", a, b)
	}
	if a.Len() != 6 || a.Empty() || !a.Contains(5) || a.Contains(6) {
		t.Errorf("Len/Empty/Contains wrong for %s", a)
	}
}

// The zero Set is usable as an empty set everywhere.
func TestZeroValue(t *testing.T) {
	var z Set
	if !z.Empty() || z.Len() != 0 || z.Contains(0) || z.String() != "-" || len(z.Slice()) != 0 {
		t.Errorf("zero Set is not empty: %v", z)
	}
	z.Add(1) // must not panic
	full := ParseList("0-3")
	if got := z.Union(full).String(); got != "0-3" {
		t.Errorf("zero.Union = %s", got)
	}
	if got := full.Union(z).String(); got != "0-3" {
		t.Errorf("Union(zero) = %s", got)
	}
	if got := full.Intersect(z).String(); got != "-" {
		t.Errorf("Intersect(zero) = %s", got)
	}
	if got := full.Sub(z).String(); got != "0-3" {
		t.Errorf("Sub(zero) = %s", got)
	}
}

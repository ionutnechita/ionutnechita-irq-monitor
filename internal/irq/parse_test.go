package irq

import (
	"reflect"
	"strings"
	"testing"
)

func parseString(t *testing.T, text string) *Snapshot {
	t.Helper()
	s, err := parse(strings.NewReader(text), readOpts{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestParseHeader(t *testing.T) {
	cases := []struct {
		line string
		want []int
	}{
		{"           CPU0       CPU1       CPU2", []int{0, 1, 2}},
		{"CPU0", []int{0}},
		// Offline CPUs have no column, so the numbering can have holes.
		{"   CPU0   CPU2   CPU3   CPU7", []int{0, 2, 3, 7}},
		{"           CPU0       CPU1\r", []int{0, 1}},
		{"cat /proc/interrupts", nil},
		{"  4:       3811          0  IR-IO-APIC    4-edge      ttyS0", nil},
		{"", nil},
	}
	for _, c := range cases {
		if got := parseHeader(c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseHeader(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

// With a CPU offline the header skips its number; counts stay aligned with
// the columns that are present.
func TestParseSparseCPUs(t *testing.T) {
	s := parseString(t, `           CPU0       CPU2       CPU3
 24:        10         20         30  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       100        200        300   Local timer interrupts
`)
	if !reflect.DeepEqual(s.CPUList, []int{0, 2, 3}) {
		t.Fatalf("CPUList = %v", s.CPUList)
	}
	if q := s.Lookup("24"); q == nil || !reflect.DeepEqual(q.Counts, []uint64{10, 20, 30}) || q.Total != 60 {
		t.Errorf("IRQ 24 = %+v", q)
	}
	if got := s.PerCPUTotal(); !reflect.DeepEqual(got, []uint64{110, 220, 330}) {
		t.Errorf("PerCPUTotal = %v", got)
	}
}

func TestParseSingleCPU(t *testing.T) {
	s := parseString(t, `           CPU0
  0:         37   IO-APIC   2-edge      timer
  8:          0   IO-APIC   8-edge      rtc0
NMI:          0   Non-maskable interrupts
ERR:          0
`)
	if len(s.IRQs) != 4 {
		t.Fatalf("got %d rows, want 4", len(s.IRQs))
	}
	q := s.Lookup("0")
	if q.Total != 37 || q.Chip != "IO-APIC" || q.HWIRQ != "2-edge" || q.ActionStr() != "timer" {
		t.Errorf("IRQ 0 = %+v", q)
	}
}

// Several devices can share one line; their names are comma separated.
func TestParseSharedIRQ(t *testing.T) {
	s := parseString(t, `           CPU0       CPU1
 16:          5          7   IO-APIC  16-fasteoi   ehci_hcd:usb1, i801_smbus
`)
	q := s.Lookup("16")
	if !reflect.DeepEqual(q.Actions, []string{"ehci_hcd:usb1", "i801_smbus"}) {
		t.Errorf("Actions = %q", q.Actions)
	}
	if q.Category != "ehci_hcd" {
		t.Errorf("Category = %q", q.Category)
	}
}

// An IRQ that is allocated but has no handler yet has an empty action.
func TestParseNoAction(t *testing.T) {
	s := parseString(t, `           CPU0       CPU1
 30:          0          0  IR-PCI-MSI-0000:00:1f.2  0-edge
`)
	q := s.Lookup("30")
	if q == nil || len(q.Actions) != 0 || q.Chip != "IR-PCI-MSI-0000:00:1f.2" || q.HWIRQ != "0-edge" {
		t.Errorf("IRQ 30 = %+v", q)
	}
}

func TestParseCRLF(t *testing.T) {
	s := parseString(t, "           CPU0       CPU1\r\n  4:       3811          0  IR-IO-APIC    4-edge      ttyS0\r\n")
	q := s.Lookup("4")
	if q == nil || q.Total != 3811 || q.ActionStr() != "ttyS0" {
		t.Errorf("IRQ 4 = %+v", q)
	}
}

func TestParseEmptyInput(t *testing.T) {
	s := parseString(t, "")
	if len(s.CPUList) != 0 || len(s.IRQs) != 0 {
		t.Errorf("snapshot = %+v", s)
	}
	if s.Lookup("0") != nil {
		t.Error("Lookup on an empty snapshot returned a row")
	}
}

// Counts are 64-bit: long-running hosts exceed 32 bits on the timer row.
func TestParseLargeCounts(t *testing.T) {
	s := parseString(t, `           CPU0       CPU1
LOC: 18446744073709551615 4294967296   Local timer interrupts
`)
	q := s.Lookup("LOC")
	if q == nil || q.Counts[0] != 18446744073709551615 || q.Counts[1] != 4294967296 {
		t.Errorf("LOC = %+v", q)
	}
}

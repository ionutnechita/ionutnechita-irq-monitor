package irq

import (
	"io"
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

// On arm64 (GIC) the hwirq number and the trigger type are separate columns,
// unlike the "2-edge" form on x86. The trigger must not become the action.
func TestParseGICRows(t *testing.T) {
	s := parseString(t, `           CPU0       CPU1
 11:      51234      49876     GICv3  27 Level     arch_timer
 14:          0          0     GICv3  23 Level     arm-pmu
 23:        310          0     GICv3 104 Edge      xhci-hcd:usb1
 40:          0          0   ITS-MSI 524288 Edge      nvme0q0
IPI0:      1200       1300       Rescheduling interrupts
`)
	rows := []struct {
		key, chip, hwirq, action, category string
	}{
		{"11", "GICv3", "27 Level", "arch_timer", "arch_timer"},
		{"14", "GICv3", "23 Level", "arm-pmu", "arm"},
		{"23", "GICv3", "104 Edge", "xhci-hcd:usb1", "xhci"},
		{"40", "ITS-MSI", "524288 Edge", "nvme0q0", "nvme-queue"},
	}
	for _, want := range rows {
		q := s.Lookup(want.key)
		if q == nil {
			t.Errorf("IRQ %q not found", want.key)
			continue
		}
		if q.Chip != want.chip || q.HWIRQ != want.hwirq || q.ActionStr() != want.action || q.Category != want.category {
			t.Errorf("IRQ %q chip/hwirq/action/category = %q/%q/%q/%q, want %q/%q/%q/%q", want.key,
				q.Chip, q.HWIRQ, q.ActionStr(), q.Category, want.chip, want.hwirq, want.action, want.category)
		}
	}
	if q := s.Lookup("IPI0"); q == nil || !q.Special || q.Total != 2500 || q.ActionStr() != "Rescheduling interrupts" {
		t.Errorf("IPI0 = %+v", q)
	}
}

// A capture copied from a terminal often carries the shell prompt around it.
// Lines that have a colon but no counts are not interrupt rows.
func TestParseIgnoresNonRows(t *testing.T) {
	s := parseString(t, `[root@host:~]# cat /proc/interrupts
           CPU0       CPU1
  4:       3811          0  IR-IO-APIC    4-edge      ttyS0

LOC:        100        200   Local timer interrupts
[root@host:~]# echo done: ok
root@host:~#
`)
	if len(s.IRQs) != 2 {
		names := []string{}
		for _, q := range s.IRQs {
			names = append(names, q.Name)
		}
		t.Fatalf("got rows %q, want only 4 and LOC", names)
	}
}

// ERR and MIS are one count for the whole system, also on a single-CPU host
// where every row has just one count.
func TestParseSystemWideRows(t *testing.T) {
	for _, text := range []string{
		"           CPU0       CPU1\nLOC:       5000       6000   Local timer interrupts\nERR:          3\nMIS:          0\n",
		"           CPU0\nLOC:       5000   Local timer interrupts\nERR:          3\nMIS:          0\n",
	} {
		s, err := parse(strings.NewReader(text), readOpts{})
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{"LOC": false, "ERR": true, "MIS": true} {
			q := s.Lookup(name)
			if q == nil {
				t.Fatalf("%d CPUs: no %s row", len(s.CPUList), name)
			}
			if q.SystemWide != want {
				t.Errorf("%d CPUs: %s SystemWide = %v, want %v", len(s.CPUList), name, q.SystemWide, want)
			}
		}
		if got := s.PerCPUTotal()[0]; got != 5000 {
			t.Errorf("%d CPUs: CPU 0 total = %d, want 5000", len(s.CPUList), got)
		}
	}
}

// The kernel writes the table row by row, each for the CPUs online at that
// moment. When a CPU comes online during the read, the rows after that have
// one count more than the header has columns. The extra count is not the
// name of the interrupt controller.
func TestParseRowWithMoreCountsThanCPUs(t *testing.T) {
	s := parseString(t, `           CPU0       CPU1       CPU2
 23:          1          2          3  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
 24:         10         20         30         40  IR-PCI-MSIX-0000:03:00.0  1-edge  nvme0q1
LOC:        100        200        300        400   Local timer interrupts
ERR:          0
`)
	q := s.Lookup("24")
	if q.Chip != "IR-PCI-MSIX-0000:03:00.0" || q.HWIRQ != "1-edge" || q.ActionStr() != "nvme0q1" || q.Category != "nvme-queue" {
		t.Errorf("IRQ 24 chip/hwirq/action/category = %q/%q/%q/%q", q.Chip, q.HWIRQ, q.ActionStr(), q.Category)
	}
	if !q.Ragged || q.Total != 100 || len(q.Counts) != 0 {
		t.Errorf("IRQ 24 Ragged/Total/Counts = %v/%d/%v, want true/100/none", q.Ragged, q.Total, q.Counts)
	}
	loc := s.Lookup("LOC")
	if loc.ActionStr() != "Local timer interrupts" || !loc.Ragged || loc.SystemWide || loc.Total != 1000 {
		t.Errorf("LOC = %+v", loc)
	}
	if q := s.Lookup("23"); q.Ragged || len(q.Counts) != 3 {
		t.Errorf("IRQ 23 = %+v", q)
	}
	if s.Lookup("ERR").Ragged {
		t.Error("ERR is ragged")
	}
	if !s.Ragged {
		t.Error("the snapshot is not marked as ragged")
	}
	// The ragged rows cannot be assigned to CPUs.
	if got := s.PerCPUTotal(); !reflect.DeepEqual(got, []uint64{1, 2, 3}) {
		t.Errorf("PerCPUTotal = %v", got)
	}
}

// A CPU that goes offline during the read leaves rows with one count less.
// Such a row still is a per-CPU row, not a system-wide count, and its counts
// do not belong to the first CPUs of the header.
func TestParseRowWithFewerCountsThanCPUs(t *testing.T) {
	s := parseString(t, `           CPU0       CPU1       CPU2       CPU3
 24:         10         20         30  IR-PCI-MSIX-0000:03:00.0  1-edge  nvme0q1
LOC:        100        200        300   Local timer interrupts
ERR:          0
`)
	for _, name := range []string{"24", "LOC"} {
		q := s.Lookup(name)
		if !q.Ragged || q.SystemWide || len(q.Counts) != 0 {
			t.Errorf("%s Ragged/SystemWide/Counts = %v/%v/%v, want true/false/none", name, q.Ragged, q.SystemWide, q.Counts)
		}
	}
	if s.Lookup("24").Total != 60 || s.Lookup("LOC").Total != 600 {
		t.Errorf("totals = %d, %d", s.Lookup("24").Total, s.Lookup("LOC").Total)
	}
	if q := s.Lookup("ERR"); q.Ragged || !q.SystemWide {
		t.Errorf("ERR = %+v", q)
	}
	if !s.Ragged {
		t.Error("the snapshot is not marked as ragged")
	}
}

func TestParseAlignedSnapshotIsNotRagged(t *testing.T) {
	s := parseString(t, "           CPU0       CPU1\nLOC:       5000       6000   Local timer interrupts\nERR:          3\n 11:      51234      49876     GICv3  27 Level     arch_timer\n")
	if s.Ragged {
		t.Error("the snapshot is marked as ragged")
	}
}

// A live read that caught the table while a CPU went on- or offline is
// taken again.
func TestReadRetriesARaggedTable(t *testing.T) {
	texts := []string{
		"           CPU0       CPU1\nLOC:       5000       6000       7000   Local timer interrupts\n",
		"           CPU0       CPU1       CPU2\nLOC:       5001       6001       7001   Local timer interrupts\n",
	}
	reads := 0
	s, err := readStable(func() (io.ReadCloser, error) {
		text := texts[min(reads, len(texts)-1)]
		reads++
		return io.NopCloser(strings.NewReader(text)), nil
	}, readOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if reads != 2 || s.Ragged || len(s.CPUList) != 3 || s.Lookup("LOC").Total != 18003 {
		t.Errorf("reads = %d, snapshot = %+v", reads, s)
	}

	// A table that stays ragged is returned as it is, not read for ever.
	reads = 0
	s, err = readStable(func() (io.ReadCloser, error) {
		reads++
		return io.NopCloser(strings.NewReader(texts[0])), nil
	}, readOpts{})
	if err != nil || !s.Ragged || reads != readAttempts {
		t.Errorf("reads = %d, ragged = %v, err = %v", reads, s.Ragged, err)
	}
}

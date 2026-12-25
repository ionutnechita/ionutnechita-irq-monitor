package irq

import (
	"path/filepath"
	"testing"
)

// TestReadFileLargeCapture parses a real /proc/interrupts from a 144-CPU
// server with ice/iavf NICs and nvme, 1111 rows wide enough (1.7 kB per line)
// to exercise the scanner buffer. The expected numbers were computed
// independently of the parser.
func TestReadFileLargeCapture(t *testing.T) {
	s, err := ReadFile(filepath.Join("testdata", "interrupts-144cpu.txt"))
	if err != nil {
		t.Fatal(err)
	}

	if len(s.CPUList) != 144 {
		t.Fatalf("got %d CPU columns, want 144", len(s.CPUList))
	}
	for i, cpu := range s.CPUList {
		if cpu != i {
			t.Fatalf("CPUList[%d] = %d", i, cpu)
		}
	}

	var numeric, special int
	var grand uint64
	for _, q := range s.IRQs {
		if q.Special {
			special++
		} else {
			numeric++
		}
		grand += q.Total
	}
	if numeric != 1092 || special != 19 {
		t.Errorf("got %d device IRQs and %d special rows, want 1092 and 19", numeric, special)
	}
	if grand != 1356923381 {
		t.Errorf("grand total = %d, want 1356923381", grand)
	}

	perCPU := s.PerCPUTotal()
	if perCPU[0] != 122248758 || perCPU[143] != 10705964 {
		t.Errorf("per-CPU totals: cpu0 = %d, cpu143 = %d", perCPU[0], perCPU[143])
	}

	rows := []struct {
		key      string
		total    uint64
		columns  int
		chip     string
		hwirq    string
		action   string
		category string
	}{
		{"0", 111, 144, "IR-IO-APIC", "2-edge", "timer", "timer"},
		{"174", 7276, 144, "IR-PCI-MSIX-0000:b6:00.0", "1-edge", "nvme0q1", "nvme-queue"},
		{"319", 30683, 144, "IR-PCI-MSIX-0000:13:00.0", "4-edge", "ice-enp19s0f0-TxRx-3", "ice-queue"},
		{"5769", 48807, 144, "IR-PCI-MSIX-0000:6c:19.6", "0-edge", "iavf-0000:6c:19.6:mbx", "iavf-mbx"},
		{"LOC", 829906306, 144, "kernel", "", "Local timer interrupts", "kernel"},
		{"CAL", 12382691, 144, "kernel", "", "Function call interrupts", "kernel"},
		{"ERR", 0, 1, "kernel", "", "", "kernel"},
		{"MIS", 0, 1, "kernel", "", "", "kernel"},
	}
	for _, want := range rows {
		q := s.Lookup(want.key)
		if q == nil {
			t.Errorf("IRQ %q not found", want.key)
			continue
		}
		if q.Total != want.total {
			t.Errorf("IRQ %q total = %d, want %d", want.key, q.Total, want.total)
		}
		if len(q.Counts) != want.columns {
			t.Errorf("IRQ %q has %d count columns, want %d", want.key, len(q.Counts), want.columns)
		}
		if q.Chip != want.chip || q.HWIRQ != want.hwirq || q.ActionStr() != want.action {
			t.Errorf("IRQ %q chip/hwirq/action = %q/%q/%q, want %q/%q/%q",
				want.key, q.Chip, q.HWIRQ, q.ActionStr(), want.chip, want.hwirq, want.action)
		}
		if q.Category != want.category {
			t.Errorf("IRQ %q category = %q, want %q", want.key, q.Category, want.category)
		}
		// An offline capture carries no affinity information.
		if !q.SMPAff.Empty() || !q.EffAff.Empty() || q.Node != -1 {
			t.Errorf("IRQ %q has affinity data from the local host", want.key)
		}
	}
}

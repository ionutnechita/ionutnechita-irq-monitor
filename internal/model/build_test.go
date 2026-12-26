package model

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IonutNechita/irq-monitor/internal/cpuset"
	"github.com/IonutNechita/irq-monitor/internal/irq"
	"github.com/IonutNechita/irq-monitor/internal/sysinfo"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// sample parses text as a /proc/interrupts capture taken at t0+offset.
func sample(t *testing.T, offset time.Duration, text string) Sample {
	t.Helper()
	path := filepath.Join(t.TempDir(), "interrupts")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := irq.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return Sample{Time: t0.Add(offset), Snap: snap}
}

func infoFor(s Sample) *sysinfo.Info {
	return sysinfo.Offline(s.Snap.CPUList, "test")
}

func category(t *testing.T, v View, name string) CategoryStat {
	t.Helper()
	for _, c := range v.Categories {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("category %q not found in %+v", name, v.Categories)
	return CategoryStat{}
}

func ipi(t *testing.T, v View, name string) IPIStat {
	t.Helper()
	for _, s := range v.IPIs {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("IPI row %q not found", name)
	return IPIStat{}
}

const before = `           CPU0       CPU1       CPU2       CPU3
 24:       1000        500          0          0  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
 25:        100        100        100        100  IR-PCI-MSIX-0000:03:00.0  1-edge  nvme0q1
 40:         10          0          0          0  IR-PCI-MSIX-0000:13:00.0  0-edge  ice-eth0-TxRx-0
LOC:       5000       6000       7000       8000   Local timer interrupts
ERR:          0
`

const after = `           CPU0       CPU1       CPU2       CPU3
 24:       1200        500          0          0  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
 25:        100        150        100        400  IR-PCI-MSIX-0000:03:00.0  1-edge  nvme0q1
 40:         10          0          0          0  IR-PCI-MSIX-0000:13:00.0  0-edge  ice-eth0-TxRx-0
LOC:       5100       6200       7300       8400   Local timer interrupts
ERR:          0
`

// The first frame has nothing to compare against: totals only, no rates.
func TestBuildFirstSample(t *testing.T) {
	cur := sample(t, 0, before)
	v := Build(infoFor(cur), Sample{}, cur)

	if v.HasRate || v.Interval != 0 || v.GrandRate != 0 {
		t.Errorf("HasRate/Interval/GrandRate = %v/%v/%v on the first sample", v.HasRate, v.Interval, v.GrandRate)
	}
	if len(v.IRQRate) != 0 {
		t.Errorf("IRQRate = %v, want empty", v.IRQRate)
	}
	if v.TotalIRQs != 5 || v.GrandTotal != 1500+400+10+26000 {
		t.Errorf("TotalIRQs/GrandTotal = %d/%d", v.TotalIRQs, v.GrandTotal)
	}

	nvme := category(t, v, "nvme-queue")
	if nvme.NumIRQs != 2 || nvme.Total != 1900 || nvme.Delta != 0 || nvme.Rate != 0 || nvme.HotCPU != -1 {
		t.Errorf("nvme-queue = %+v", nvme)
	}
	// Without rates the categories are ordered by lifetime total.
	if v.Categories[0].Name != "kernel" || v.Categories[1].Name != "nvme-queue" || v.Categories[2].Name != "ice-queue" {
		t.Errorf("category order = %+v", v.Categories)
	}

	wantTotals := []uint64{6110, 6600, 7100, 8100}
	wantActive := []int{4, 3, 2, 2}
	for i, c := range v.Cores {
		if c.CPU != i || c.Total != wantTotals[i] || c.ActiveIRQs != wantActive[i] || c.Rate != 0 {
			t.Errorf("core %d = %+v", i, c)
		}
	}

	loc := ipi(t, v, "LOC")
	if loc.Total != 26000 || loc.Desc != "Local timer interrupts" || loc.Rate != 0 {
		t.Errorf("LOC = %+v", loc)
	}
	if len(v.IPIs) != 2 {
		t.Errorf("got %d IPI rows, want LOC and ERR", len(v.IPIs))
	}
}

func TestBuildRates(t *testing.T) {
	prev := sample(t, 0, before)
	cur := sample(t, 2*time.Second, after)
	v := Build(infoFor(cur), prev, cur)

	if !v.HasRate || v.Interval != 2*time.Second {
		t.Fatalf("HasRate/Interval = %v/%v", v.HasRate, v.Interval)
	}
	wantIRQ := map[string]float64{"24": 100, "25": 175, "40": 0, "LOC": 500, "ERR": 0}
	for name, want := range wantIRQ {
		if got := v.IRQRate[name]; got != want {
			t.Errorf("IRQRate[%s] = %v, want %v", name, got, want)
		}
	}

	nvme := category(t, v, "nvme-queue")
	if nvme.Delta != 550 || nvme.Rate != 275 {
		t.Errorf("nvme-queue delta/rate = %d/%v", nvme.Delta, nvme.Rate)
	}
	// IRQ 25 gained 300 on CPU3, more than IRQ 24's 200 on CPU0.
	if nvme.HotCPU != 3 {
		t.Errorf("nvme-queue HotCPU = %d, want 3", nvme.HotCPU)
	}
	if ice := category(t, v, "ice-queue"); ice.Rate != 0 || ice.HotCPU != -1 {
		t.Errorf("idle category = %+v", ice)
	}
	// With rates the busiest category comes first.
	if v.Categories[0].Name != "kernel" || v.Categories[1].Name != "nvme-queue" {
		t.Errorf("category order = %+v", v.Categories)
	}

	wantCore := []float64{150, 125, 150, 350}
	var sum float64
	for i, c := range v.Cores {
		if c.Rate != wantCore[i] {
			t.Errorf("core %d rate = %v, want %v", i, c.Rate, wantCore[i])
		}
		sum += wantCore[i]
	}
	if v.GrandRate != sum {
		t.Errorf("GrandRate = %v, want %v", v.GrandRate, sum)
	}

	loc := ipi(t, v, "LOC")
	wantLOC := []float64{50, 100, 150, 200}
	for i, want := range wantLOC {
		if loc.PerCPURate[i] != want {
			t.Errorf("LOC CPU%d rate = %v, want %v", i, loc.PerCPURate[i], want)
		}
	}
	if loc.Rate != 500 {
		t.Errorf("LOC rate = %v", loc.Rate)
	}
}

// Two samples with the same timestamp must not divide by zero.
func TestBuildZeroInterval(t *testing.T) {
	prev := sample(t, 0, before)
	cur := sample(t, 0, after)
	v := Build(infoFor(cur), prev, cur)
	if v.HasRate || v.GrandRate != 0 || len(v.IRQRate) != 0 {
		t.Errorf("HasRate/GrandRate/IRQRate = %v/%v/%v", v.HasRate, v.GrandRate, v.IRQRate)
	}
	for _, c := range v.Cores {
		if c.Rate != 0 {
			t.Errorf("core %d rate = %v", c.CPU, c.Rate)
		}
	}
}

// A counter that went backwards (driver reload re-using the IRQ number)
// contributes nothing for that interval rather than a huge wrapped delta.
func TestBuildCounterReset(t *testing.T) {
	prev := sample(t, 0, `           CPU0       CPU1
 24:       9000       9000  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
`)
	cur := sample(t, time.Second, `           CPU0       CPU1
 24:          5       9100  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
`)
	v := Build(infoFor(cur), prev, cur)
	if got := v.IRQRate["24"]; got != 100 {
		t.Errorf("IRQRate = %v, want 100 (CPU1 only)", got)
	}
	if v.Cores[0].Rate != 0 || v.Cores[1].Rate != 100 {
		t.Errorf("core rates = %v, %v", v.Cores[0].Rate, v.Cores[1].Rate)
	}
}

// An IRQ that was not present in the previous sample has no baseline, so its
// lifetime count is not reported as a burst.
func TestBuildNewIRQ(t *testing.T) {
	prev := sample(t, 0, `           CPU0       CPU1
 24:        100        100  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
`)
	cur := sample(t, time.Second, `           CPU0       CPU1
 24:        110        100  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
 99:      50000      60000  IR-PCI-MSIX-0000:13:00.0  0-edge  ice-eth0-TxRx-0
`)
	v := Build(infoFor(cur), prev, cur)
	if got := v.IRQRate["99"]; got != 0 {
		t.Errorf("new IRQ rate = %v, want 0", got)
	}
	if v.GrandRate != 10 {
		t.Errorf("GrandRate = %v, want 10", v.GrandRate)
	}
}

func TestBuildAffinityCounts(t *testing.T) {
	cur := sample(t, 0, before)
	cur.Snap.Lookup("24").EffAff = cpuset.ParseList("0")
	cur.Snap.Lookup("25").EffAff = cpuset.ParseList("3")
	cur.Snap.Lookup("40").EffAff = cpuset.ParseList("0,2")
	v := Build(infoFor(cur), Sample{}, cur)

	wantAff := []int{2, 0, 1, 1}
	for i, c := range v.Cores {
		if c.AffIRQs != wantAff[i] {
			t.Errorf("core %d AffIRQs = %d, want %d", i, c.AffIRQs, wantAff[i])
		}
	}
	if got := category(t, v, "nvme-queue").EffCPUs.String(); got != "0,3" {
		t.Errorf("nvme-queue EffCPUs = %s", got)
	}
}

// /proc/interrupts has no column for an offline CPU, so the columns shift
// when one goes away. Deltas must still compare each CPU with itself.
func TestBuildCPUOfflined(t *testing.T) {
	prev := sample(t, 0, `           CPU0       CPU1       CPU2       CPU3
 24:        100       5000        200        300  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       1000       9000       2000       3000   Local timer interrupts
`)
	cur := sample(t, time.Second, `           CPU0       CPU2       CPU3
 24:        110        220        330  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       1010       2020       3030   Local timer interrupts
`)
	v := Build(infoFor(cur), prev, cur)

	if got := v.IRQRate["24"]; got != 60 {
		t.Errorf("IRQRate[24] = %v, want 60", got)
	}
	wantCore := map[int]float64{0: 20, 2: 40, 3: 60}
	for _, c := range v.Cores {
		if c.Rate != wantCore[c.CPU] {
			t.Errorf("CPU%d rate = %v, want %v", c.CPU, c.Rate, wantCore[c.CPU])
		}
	}
	loc := ipi(t, v, "LOC")
	for i, want := range []float64{10, 20, 30} {
		if loc.PerCPURate[i] != want {
			t.Errorf("LOC column %d rate = %v, want %v", i, loc.PerCPURate[i], want)
		}
	}
	if got := category(t, v, "nvme-queue").HotCPU; got != 3 {
		t.Errorf("HotCPU = %d, want 3", got)
	}
}

// A CPU that came online between samples has no baseline: its lifetime
// counts are not a rate, and the other CPUs keep their own baselines.
func TestBuildCPUOnlined(t *testing.T) {
	prev := sample(t, 0, `           CPU0       CPU2
LOC:       1000       2000   Local timer interrupts
`)
	cur := sample(t, time.Second, `           CPU0       CPU1       CPU2
LOC:       1010       7777       2020   Local timer interrupts
`)
	v := Build(infoFor(cur), prev, cur)

	loc := ipi(t, v, "LOC")
	for i, want := range []float64{10, 0, 20} {
		if loc.PerCPURate[i] != want {
			t.Errorf("LOC column %d rate = %v, want %v", i, loc.PerCPURate[i], want)
		}
	}
	if loc.Rate != 30 || v.GrandRate != 30 {
		t.Errorf("LOC rate/GrandRate = %v/%v, want 30", loc.Rate, v.GrandRate)
	}
}

// The isolation view uses the same per-CPU deltas.
func TestBuildIsolationCPUOfflined(t *testing.T) {
	prev := sample(t, 0, `           CPU0       CPU1       CPU2       CPU3
 24:        100       5000        200        300  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
`)
	cur := sample(t, time.Second, `           CPU0       CPU2       CPU3
 24:        100        200        300  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
`)
	info := infoFor(cur)
	info.Isolcpus = cpuset.ParseList("2-3")
	v := Build(info, prev, cur)

	// Nothing fired anywhere; comparing by column position would see CPU2's
	// 200 against CPU1's 5000 and CPU3's 300 against CPU2's 200.
	for _, lk := range v.Leaks {
		if lk.Firing || lk.IsolDelta != 0 {
			t.Errorf("leak reported as firing: %+v", lk)
		}
	}
}

// The hot CPU is the busiest CPU of the whole category, not of whichever
// member IRQ happens to come last in /proc/interrupts.
func TestBuildHotCPUAcrossIRQs(t *testing.T) {
	prev := sample(t, 0, `           CPU0       CPU1       CPU2       CPU3
 41:          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  1-edge  ice-eth0-TxRx-0
 42:          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  2-edge  ice-eth0-TxRx-1
 43:          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  3-edge  ice-eth0-TxRx-2
 44:          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  4-edge  ice-eth0-TxRx-3
`)
	cur := sample(t, time.Second, `           CPU0       CPU1       CPU2       CPU3
 41:          0      30000          0          0  IR-PCI-MSIX-0000:13:00.0  1-edge  ice-eth0-TxRx-0
 42:          0          0       2000          0  IR-PCI-MSIX-0000:13:00.0  2-edge  ice-eth0-TxRx-1
 43:          0          0          0      20000  IR-PCI-MSIX-0000:13:00.0  3-edge  ice-eth0-TxRx-2
 44:          0          0          0      15000  IR-PCI-MSIX-0000:13:00.0  4-edge  ice-eth0-TxRx-3
`)
	v := Build(infoFor(cur), prev, cur)
	// CPU3 took 35000 over two IRQs, more than CPU1's 30000 from one.
	if got := category(t, v, "ice-queue").HotCPU; got != 3 {
		t.Errorf("HotCPU = %d, want 3", got)
	}
}

// Categories with equal activity keep the order of /proc/interrupts, so
// idle rows do not move around between frames of the live view.
func TestBuildCategoryOrderIsStable(t *testing.T) {
	text := "           CPU0\n"
	byTotal := map[int][]string{}
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("dev%02d", i)
		total := (i * 7) % 3 // three groups of tied categories, interleaved
		text += fmt.Sprintf("%3d: %10d  IO-APIC  1-edge  %s\n", i+1, total, name)
		byTotal[total] = append(byTotal[total], name)
	}
	want := append(append(byTotal[2], byTotal[1]...), byTotal[0]...)

	cur := sample(t, 0, text)
	v := Build(infoFor(cur), Sample{}, cur)
	if len(v.Categories) != len(want) {
		t.Fatalf("got %d categories, want %d", len(v.Categories), len(want))
	}
	for i, c := range v.Categories {
		if c.Name != want[i] {
			t.Fatalf("category %d = %q, want %q (tied categories were reordered)", i, c.Name, want[i])
		}
	}
}

const errBefore = `           CPU0       CPU1
 24:       1000        500  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       5000       6000   Local timer interrupts
ERR:          7
MIS:          0
`

const errAfter = `           CPU0       CPU1
 24:       1200        500  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       5100       6200   Local timer interrupts
ERR:         11
MIS:          0
`

// ERR and MIS are one count for the whole system. /proc/interrupts prints
// it in the first column, but it does not belong to CPU 0: it must not be
// added to that core's total, rate or active IRQs, nor be reported as
// landing on CPU 0 when that CPU is isolated. It still counts for the
// kernel category and the grand total.
func TestBuildSystemWideCounters(t *testing.T) {
	prev := sample(t, 0, errBefore)
	cur := sample(t, 2*time.Second, errAfter)
	info := infoFor(cur)
	info.Isolcpus = cpuset.ParseList("0")
	v := Build(info, prev, cur)

	c0 := v.Cores[0]
	if c0.Total != 1200+5100 || c0.Rate != (200+100)/2.0 || c0.ActiveIRQs != 2 {
		t.Errorf("CPU 0 total/rate/active = %d/%v/%d, want 6300/150/2 (without ERR)", c0.Total, c0.Rate, c0.ActiveIRQs)
	}

	e := ipi(t, v, "ERR")
	if !e.SystemWide || e.Total != 11 || e.Rate != 2 || len(e.PerCPU) != 0 || len(e.PerCPURate) != 0 {
		t.Errorf("ERR = %+v, want system-wide, total 11, rate 2, no per-CPU values", e)
	}
	if loc := ipi(t, v, "LOC"); loc.SystemWide || len(loc.PerCPU) != 2 {
		t.Errorf("LOC = %+v, want a per-CPU row", loc)
	}
	if v.IRQRate["ERR"] != 2 {
		t.Errorf("IRQRate[ERR] = %v, want 2", v.IRQRate["ERR"])
	}

	kernel := category(t, v, "kernel")
	if kernel.Total != 11300+11 || kernel.Delta != 300+4 || kernel.HotCPU != 1 {
		t.Errorf("kernel category = %+v, want total 11311, delta 304, hot CPU 1", kernel)
	}
	if v.GrandTotal != 1700+11300+11 || v.GrandRate != (200+300+4)/2.0 {
		t.Errorf("grand total/rate = %d/%v, want 13011/252", v.GrandTotal, v.GrandRate)
	}

	for _, ii := range v.IsolIPIs {
		if ii.Name == "ERR" || ii.Name == "MIS" {
			t.Errorf("%s is reported on the isolated CPU 0: %+v", ii.Name, ii)
		}
	}
}

// A row that the kernel wrote for another set of CPUs than the header (a CPU
// went on- or offline during the read) has no per-CPU values: it counts for
// its category and the total, but gives no rate, neither in this frame nor
// as the baseline of the next one.
func TestBuildRaggedRow(t *testing.T) {
	aligned := `           CPU0       CPU1       CPU2       CPU3
 24:        100        200        300        400  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       1000       2000       3000       4000   Local timer interrupts
`
	// CPU1 went offline after the header was written.
	ragged := `           CPU0       CPU1       CPU2       CPU3
 24:        110        310        410  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       1010       3010       4010   Local timer interrupts
`
	later := `           CPU0       CPU2       CPU3
 24:        120        320        420  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
LOC:       1020       3020       4020   Local timer interrupts
`
	first := sample(t, 0, aligned)
	second := sample(t, time.Second, ragged)
	third := sample(t, 2*time.Second, later)

	for name, v := range map[string]View{
		"ragged frame":       Build(infoFor(second), first, second),
		"frame after ragged": Build(infoFor(third), second, third),
	} {
		if v.GrandRate != 0 || v.IRQRate["24"] != 0 || ipi(t, v, "LOC").Rate != 0 {
			t.Errorf("%s: rates grand/24/LOC = %v/%v/%v, want none", name, v.GrandRate, v.IRQRate["24"], ipi(t, v, "LOC").Rate)
		}
		for _, c := range v.Cores {
			if c.Rate != 0 {
				t.Errorf("%s: CPU%d rate = %v, want 0", name, c.CPU, c.Rate)
			}
		}
	}
	v := Build(infoFor(second), first, second)
	if v.GrandTotal != 830+8030 || category(t, v, "nvme-queue").Total != 830 {
		t.Errorf("totals = %d, %d", v.GrandTotal, category(t, v, "nvme-queue").Total)
	}
	if loc := ipi(t, v, "LOC"); loc.SystemWide || len(loc.PerCPU) != 0 {
		t.Errorf("LOC SystemWide/PerCPU = %v/%v", loc.SystemWide, loc.PerCPU)
	}
	for _, c := range v.Cores {
		if c.Total != 0 {
			t.Errorf("CPU%d total = %d: a ragged row was assigned to CPUs", c.CPU, c.Total)
		}
	}
}

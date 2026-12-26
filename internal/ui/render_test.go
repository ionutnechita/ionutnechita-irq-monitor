package ui

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/IonutNechita/irq-monitor/internal/cpuset"
	"github.com/IonutNechita/irq-monitor/internal/irq"
	"github.com/IonutNechita/irq-monitor/internal/model"
	"github.com/IonutNechita/irq-monitor/internal/sysinfo"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/")

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("output differs from %s (run 'go test ./internal/ui -update' after an intended change)\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

// An 8-CPU host: CPUs 4-7 isolated, two NUMA nodes, SMT pairs (0,4) (1,5)
// (2,6) (3,7).
const interruptsBefore = `           CPU0       CPU1       CPU2       CPU3       CPU4       CPU5       CPU6       CPU7
  4:       3811          0        183          0          0          0          0          0  IR-IO-APIC    4-edge      ttyS0
 24:    1000000     500000          0          0          0          0          0          0  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
 25:     100000     100000     100000     100000          0          0          0          0  IR-PCI-MSIX-0000:03:00.0  1-edge  nvme0q1
 26:          0          0          0          0          0          0       2000          0  IR-PCI-MSIX-0000:03:00.0  2-edge  nvme0q2
 40:      40000          0          0          0          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  0-edge  ice-0000:13:00.0:misc
 41:          0    2500000          0          0          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  1-edge  ice-eth0-TxRx-0
 42:          0          0    2400000          0          0       7000          0          0  IR-PCI-MSIX-0000:13:00.0  2-edge  ice-eth0-TxRx-1
 50:          0          0          0          0          0          0          0          0  IR-PCI-MSI-0000:00:14.0  0-edge  xhci_hcd
NMI:          0          0          0          0          0          0          0          0   Non-maskable interrupts
LOC: 3104118942   92641875   81234567   80123456        849        850        844        847   Local timer interrupts
RES:    4800000    5000000    4100000    3900000          1          1          1          2   Rescheduling interrupts
CAL:    2200000    2300000    2100000    2000000      18300      18300      18300      18300   Function call interrupts
ERR:          0
`

const interruptsAfter = `           CPU0       CPU1       CPU2       CPU3       CPU4       CPU5       CPU6       CPU7
  4:       3811          0        183          0          0          0          0          0  IR-IO-APIC    4-edge      ttyS0
 24:    1000400     500000          0          0          0          0          0          0  IR-PCI-MSIX-0000:03:00.0  0-edge  nvme0q0
 25:     100000     100100     100000     100600          0          0          0          0  IR-PCI-MSIX-0000:03:00.0  1-edge  nvme0q1
 26:          0          0          0          0          0          0       2000          0  IR-PCI-MSIX-0000:03:00.0  2-edge  nvme0q2
 40:      40002          0          0          0          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  0-edge  ice-0000:13:00.0:misc
 41:          0    2530000          0          0          0          0          0          0  IR-PCI-MSIX-0000:13:00.0  1-edge  ice-eth0-TxRx-0
 42:          0          0    2402000          0          0       7250          0          0  IR-PCI-MSIX-0000:13:00.0  2-edge  ice-eth0-TxRx-1
 50:          0          0          0          0          0          0          0          0  IR-PCI-MSI-0000:00:14.0  0-edge  xhci_hcd
NMI:          0          0          0          0          0          0          0          0   Non-maskable interrupts
LOC: 3104120942   92643875   81236567   80125456        849        850        846        847   Local timer interrupts
RES:    4800100    5000300    4100050    3900020          1          1          1          2   Rescheduling interrupts
CAL:    2200010    2300010    2100010    2000010      18300      18304      18300      18300   Function call interrupts
ERR:          0
`

func testInfo() *sysinfo.Info {
	info := sysinfo.Offline([]int{0, 1, 2, 3, 4, 5, 6, 7}, "6.12.0-test")
	info.Realtime = true
	info.Isolcpus = cpuset.ParseList("4-7")
	info.NohzFull = cpuset.ParseList("4-7")
	info.RcuNocbs = cpuset.ParseList("4-6")
	info.IrqAffinity = cpuset.ParseList("0-3")
	info.DefaultAff = cpuset.ParseMask("0f")
	info.NodeCPUs = map[int]cpuset.Set{0: cpuset.ParseList("0-1,4-5"), 1: cpuset.ParseList("2-3,6-7")}
	for cpu := 0; cpu < 8; cpu++ {
		info.CPUNode[cpu] = (cpu % 4) / 2
		info.CoreID[cpu] = cpu % 4
		sib := cpuset.New()
		sib.Add((cpu + 4) % 8)
		info.Sibling[cpu] = sib
	}
	return info
}

func testSample(t *testing.T, text string, at time.Duration) model.Sample {
	t.Helper()
	path := filepath.Join(t.TempDir(), "interrupts")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := irq.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	affinity := map[string][2]string{ // effective, requested
		"4":  {"0", "0-3"},
		"24": {"0", "0"},
		"25": {"3", "0-3"},
		"26": {"6", "6"}, // managed queue pinned to an isolated CPU
		"40": {"0", "0-3"},
		"41": {"1", "0-3"},
		"42": {"5", "0-7"}, // steerable, firing on an isolated CPU
		"50": {"4", "0-7"}, // reaches an isolated CPU but idle
	}
	for name, aff := range affinity {
		q := snap.Lookup(name)
		q.EffAff = cpuset.ParseList(aff[0])
		q.SMPAff = cpuset.ParseList(aff[1])
	}
	return model.Sample{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(at), Snap: snap}
}

// rateView is a frame with rates (two samples 2s apart); totalView is a
// first frame with lifetime totals only.
func rateView(t *testing.T) model.View {
	t.Helper()
	return model.Build(testInfo(), testSample(t, interruptsBefore, 0), testSample(t, interruptsAfter, 2*time.Second))
}

func totalView(t *testing.T) model.View {
	t.Helper()
	return model.Build(testInfo(), model.Sample{}, testSample(t, interruptsAfter, 0))
}

func TestFrameGolden(t *testing.T) {
	cases := []struct {
		golden string
		opt    Options
		rates  bool
	}{
		{"all-rates.golden", Options{View: "all", Width: 120}, true},
		{"all-totals.golden", Options{View: "all", Width: 120}, false},
		{"category.golden", Options{View: "category", Width: 100}, true},
		{"category-filter.golden", Options{View: "category", Width: 100, Filter: map[string]bool{"ice": true, "nvme-queue": true}}, true},
		{"core.golden", Options{View: "core", Width: 120}, true},
		{"core-narrow.golden", Options{View: "core", Width: 60, NoZero: true}, false},
		{"core-columns.golden", Options{View: "core", Width: 120, Columns: 2}, true},
		{"core-columns-nobar.golden", Options{View: "core", Width: 100, Columns: 2, CPUFilter: cpuset.ParseList("0-2,6")}, false},
		{"core-auto-columns.golden", Options{View: "core", Width: 160, Height: 12}, true},
		{"irq.golden", Options{View: "irq", Width: 120}, true},
		{"irq-top.golden", Options{View: "irq", Width: 80, Top: 3, NoZero: true}, false},
		{"irq-cpu.golden", Options{View: "irq", Width: 120, CPUFilter: cpuset.ParseList("4-7"), NoTrunc: true}, true},
		{"ipi-rates.golden", Options{View: "ipi", Width: 120}, true},
		{"ipi-totals.golden", Options{View: "ipi", Width: 120, NoZero: true}, false},
		{"ipi-wrapped.golden", Options{View: "ipi", Width: 52}, false},
		{"ipi-cpu.golden", Options{View: "ipi", Width: 120, CPUFilter: cpuset.ParseList("4-7")}, true},
		{"isolation-rates.golden", Options{View: "isolation", Width: 120}, true},
		{"isolation-totals.golden", Options{View: "isol", Width: 120, Top: 2}, false},
	}
	for _, c := range cases {
		v := totalView(t)
		if c.rates {
			v = rateView(t)
		}
		got := New(testInfo(), c.opt).Frame(v)
		checkGolden(t, c.golden, []byte(got))
	}
}

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*m")

// Colour must only add escape sequences: with them stripped, every view is
// identical to its plain rendering, so padding never counts invisible bytes.
func TestColorDoesNotChangeLayout(t *testing.T) {
	for _, view := range []string{"all", "category", "core", "irq", "ipi", "isolation"} {
		for _, columns := range []int{1, 2} {
			for _, v := range []model.View{rateView(t), totalView(t)} {
				opt := Options{View: view, Width: 120, Columns: columns}
				plain := New(testInfo(), opt).Frame(v)
				opt.Color = true
				colored := New(testInfo(), opt).Frame(v)
				if colored == plain {
					t.Errorf("view %s: Color had no effect", view)
				}
				if stripped := ansiRe.ReplaceAllString(colored, ""); stripped != plain {
					t.Errorf("view %s, columns %d: colored output differs after stripping escapes\n--- colored ---\n%s\n--- plain ---\n%s",
						view, columns, stripped, plain)
				}
			}
		}
	}
}

func TestIsolationWithoutIsolcpus(t *testing.T) {
	info := sysinfo.Offline([]int{0, 1, 2, 3, 4, 5, 6, 7}, "6.12.0-test")
	v := model.Build(info, model.Sample{}, testSample(t, interruptsAfter, 0))
	out := New(info, Options{View: "isolation"}).Frame(v)
	if !strings.Contains(out, "no isolcpus= configured") {
		t.Errorf("missing 'no isolcpus' note:\n%s", out)
	}
}

func TestCatIncluded(t *testing.T) {
	r := New(testInfo(), Options{Filter: map[string]bool{"ice": true, "iavf-mbx": true}})
	cases := map[string]bool{
		"ice":           true,
		"ice-queue":     true,
		"ice-ctrl-txrx": true,
		"iavf-mbx":      true,
		"iavf-queue":    false,
		"nvme-queue":    false,
		"kernel":        false,
	}
	for name, want := range cases {
		if got := r.catIncluded(name); got != want {
			t.Errorf("catIncluded(%q) = %v, want %v", name, got, want)
		}
	}
	if all := New(testInfo(), Options{}); !all.catIncluded("anything") {
		t.Error("no filter must include every category")
	}
}

func TestAutoCols(t *testing.T) {
	cases := []struct {
		view          string
		width, height int
		cpus          int
		want          int
	}{
		{"core", 200, 0, 144, 1},  // unknown height: single column
		{"core", 200, 50, 8, 1},   // fits
		{"core", 200, 50, 144, 4}, // 42 usable rows
		{"core", 100, 50, 144, 2}, // only two 44-column cells fit
		{"core", 40, 50, 144, 1},  // too narrow to fold at all
		{"core", 400, 10, 144, 6}, // capped at 6
		{"all", 200, 50, 144, 4},  // categories block leaves 14 rows -> capped by width
		{"core", 200, 50, 0, 1},
	}
	for _, c := range cases {
		r := New(testInfo(), Options{View: c.view, Width: c.width, Height: c.height})
		if got := r.autoCols(c.cpus); got != c.want {
			t.Errorf("autoCols(view=%s width=%d height=%d cpus=%d) = %d, want %d",
				c.view, c.width, c.height, c.cpus, got, c.want)
		}
	}
}

func TestJSONGolden(t *testing.T) {
	out, err := JSON(testInfo(), rateView(t), JSONSections{IRQs: true, IPIPerCPU: true})
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "view.golden.json", append(out, '\n'))

	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	if decoded["has_rate"] != true || decoded["interval_sec"] != 2.0 || decoded["isolcpus"] != "4-7" {
		t.Errorf("has_rate/interval_sec/isolcpus = %v/%v/%v", decoded["has_rate"], decoded["interval_sec"], decoded["isolcpus"])
	}
	if n := len(decoded["irqs"].([]any)); n != 13 {
		t.Errorf("got %d irqs, want 13", n)
	}

	// The per-IRQ array is only emitted on request.
	out, err = JSON(testInfo(), rateView(t), JSONSections{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(`"irqs"`)) {
		t.Error("irqs present although not requested")
	}
	// The IPI rows stay, without their per-CPU matrix.
	if !bytes.Contains(out, []byte(`"ipis"`)) || bytes.Contains(out, []byte(`"per_cpu"`)) {
		t.Error("want ipis without per_cpu when the matrix is not requested")
	}
}

// Each value in the isolation table must sit under its column heading.
func TestIsolationColumnsAlign(t *testing.T) {
	out := New(testInfo(), Options{View: "isolation", Width: 120}).Frame(rateView(t))
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		if !strings.Contains(line, "ON-ISOL") {
			continue
		}
		header, row := line, lines[i+1]
		for _, col := range []struct{ heading, value string }{
			{"CATEGORY", "ice-queue"},
			{"ACTIONS", "ice-eth0-TxRx-1"},
		} {
			if h, v := strings.Index(header, col.heading), strings.Index(row, col.value); h != v {
				t.Errorf("%s starts at column %d but its value %q at %d\n%s\n%s", col.heading, h, col.value, v, header, row)
			}
		}
		// IRQ numbers are right-aligned under the right edge of "IRQ".
		if h, v := strings.Index(header, "IRQ")+len("IRQ"), strings.Index(row, "42")+len("42"); h != v {
			t.Errorf("IRQ column ends at %d but the number at %d\n%s\n%s", h, v, header, row)
		}
		return
	}
	t.Fatalf("no isolation table in:\n%s", out)
}

// A capture from another host has no affinity files. --cpu must then select
// IRQs by the CPUs they fired on rather than matching nothing at all.
func TestIRQViewCPUFilterWithoutAffinity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "interrupts")
	if err := os.WriteFile(path, []byte(interruptsAfter), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := irq.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info := sysinfo.Offline(snap.CPUList, "(capture)")
	v := model.Build(info, model.Sample{}, model.Sample{Snap: snap})

	out := New(info, Options{View: "irq", Width: 120, CPUFilter: cpuset.ParseList("4-7")}).Frame(v)
	for _, want := range []string{"nvme0q2", "ice-eth0-TxRx-1"} { // fired on CPU6 and CPU5
		if !strings.Contains(out, want) {
			t.Errorf("IRQ %s fired on a selected CPU but is not listed:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"nvme0q0", "ttyS0", "xhci_hcd", "ice-eth0-TxRx-0"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("IRQ %s never fired on CPUs 4-7 but is listed:\n%s", unwanted, out)
		}
	}
}

// The JSON output carries the same kernel/IPI counters as the ipi view. The
// expected numbers are summed here from the text of a real 144-CPU capture,
// independently of the parser.
func TestJSONIPIs144CPU(t *testing.T) {
	path := filepath.Join("..", "irq", "testdata", "interrupts-144cpu.txt")
	sample, err := model.TakeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info := sysinfo.Offline(sample.Snap.CPUList, "(capture)")
	out, err := JSON(info, model.Build(info, model.Sample{}, sample), SectionsForView("ipi"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		IRQs []json.RawMessage `json:"irqs"`
		IPIs []struct {
			Name   string  `json:"name"`
			Desc   string  `json:"description"`
			Total  uint64  `json:"total"`
			Rate   float64 `json:"rate"`
			PerCPU []struct {
				CPU   int     `json:"cpu"`
				Total uint64  `json:"total"`
				Rate  float64 `json:"rate"`
			} `json:"per_cpu"`
		} `json:"ipis"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.IRQs) != 0 {
		t.Errorf("the ipi view carries %d irqs, want none", len(doc.IRQs))
	}

	// Per-CPU counts of every non-numeric row, straight from the capture.
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		counts []uint64
		desc   string
	}
	want := map[string]row{}
	var order []string
	for _, line := range strings.Split(string(text), "\n")[1:] {
		name, rest, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "" || name[0] >= '0' && name[0] <= '9' {
			continue
		}
		var r row
		fields := strings.Fields(rest)
		for len(fields) > 0 {
			n, err := strconv.ParseUint(fields[0], 10, 64)
			if err != nil {
				break
			}
			r.counts = append(r.counts, n)
			fields = fields[1:]
		}
		r.desc = strings.Join(fields, " ")
		want[name] = r
		order = append(order, name)
	}
	if len(order) != 19 {
		t.Fatalf("capture has %d kernel rows, want 19", len(order))
	}

	if len(doc.IPIs) != len(order) {
		t.Fatalf("got %d ipis, want %d", len(doc.IPIs), len(order))
	}
	for i, ipi := range doc.IPIs {
		if ipi.Name != order[i] {
			t.Fatalf("ipis[%d] = %s, want %s (capture order)", i, ipi.Name, order[i])
		}
		w := want[ipi.Name]
		var total uint64
		for _, c := range w.counts {
			total += c
		}
		if ipi.Total != total || ipi.Desc != w.desc || ipi.Rate != 0 {
			t.Errorf("%s: total %d desc %q rate %v, want %d %q 0", ipi.Name, ipi.Total, ipi.Desc, ipi.Rate, total, w.desc)
		}
		// ERR and MIS are one system-wide count, not a per-CPU row.
		if len(w.counts) != 144 {
			if len(ipi.PerCPU) != 0 {
				t.Errorf("%s has %d counts in the capture but %d per_cpu entries", ipi.Name, len(w.counts), len(ipi.PerCPU))
			}
			continue
		}
		if len(ipi.PerCPU) != 144 {
			t.Errorf("%s: %d per_cpu entries, want 144", ipi.Name, len(ipi.PerCPU))
			continue
		}
		for cpu, c := range ipi.PerCPU {
			if c.CPU != cpu || c.Total != w.counts[cpu] {
				t.Errorf("%s per_cpu[%d] = cpu %d total %d, want cpu %d total %d", ipi.Name, cpu, c.CPU, c.Total, cpu, w.counts[cpu])
				break
			}
		}
	}
	// Spot values read off the capture by hand.
	if loc := doc.IPIs[1]; loc.Name != "LOC" || loc.Total != 829906306 || loc.PerCPU[0].Total != 104118942 || loc.PerCPU[143].Total != 1236218 {
		t.Errorf("LOC = total %d, cpu0 %d, cpu143 %d", loc.Total, loc.PerCPU[0].Total, loc.PerCPU[143].Total)
	}
}

// A category name longer than the default column must not run into the next
// column, and distinct long names must stay distinguishable.
func TestIRQViewLongCategory(t *testing.T) {
	v := totalView(t)
	v.Cur.Lookup("40").Category = "mlx5_core-queue"
	v.Cur.Lookup("41").Category = "mlx5_core-ctrl"
	out := New(testInfo(), Options{View: "irq", Width: 120}).Frame(v)

	lines := strings.Split(out, "\n")
	var header string
	for _, line := range lines {
		if strings.Contains(line, "CATEGORY") {
			header = line
		}
	}
	effCol := utf8.RuneCountInString(header[:strings.Index(header, "EFF")])
	for _, want := range []string{"mlx5_core-queue  ", "mlx5_core-ctrl  "} {
		if !strings.Contains(out, want) {
			t.Errorf("irq view does not show %q followed by a gap:\n%s", want, out)
		}
	}
	// Every row keeps its affinity under the EFF heading.
	for _, name := range []string{"40", "41", "24"} {
		q := v.Cur.Lookup(name)
		var row string
		for _, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), name+" ") {
				row = line
			}
		}
		runes := []rune(row)
		eff := q.EffAff.String()
		if len(runes) < effCol+len(eff) || string(runes[effCol:effCol+len(eff)]) != eff || runes[effCol-1] != ' ' {
			t.Errorf("IRQ %s: affinity %q is not at column %d of %q", name, eff, effCol, row)
		}
	}
}

// In the isolation table a value as wide as its column must still be
// separated from the next column.
func TestIsolationColumnsKeepAGap(t *testing.T) {
	v := rateView(t)
	if len(v.Leaks) == 0 {
		t.Fatal("no leaks in the test view")
	}
	v.Leaks[0].Category = "mlx5_core-queue"
	v.Leaks[0].OnIsol = cpuset.ParseList("4,6")
	v.Leaks[0].Eff = cpuset.ParseList("0,2,4,6")
	v.Leaks[0].SMP = cpuset.ParseList("0,2,4,6-7")
	out := New(testInfo(), Options{View: "isolation", Width: 140}).Frame(v)
	want := "mlx5_core-queue  4,6 "
	if !strings.Contains(out, want) {
		t.Errorf("isolation view does not contain %q:\n%s", want, out)
	}
	for _, want := range []string{" 0,2,4,6  ", " 0,2,4,6-7  "} {
		if !strings.Contains(out, want) {
			t.Errorf("isolation view does not contain %q with a gap after it:\n%s", want, out)
		}
	}
}

// tableRows returns the lines of out that start with one of the IRQ names,
// ignoring the leading marker of the isolation table.
func tableRows(out string, names ...string) []string {
	var rows []string
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimLeft(line, " !M")
		for _, name := range names {
			if strings.HasPrefix(trimmed, name+"  ") {
				rows = append(rows, line)
			}
		}
	}
	return rows
}

// The category column of the IRQ view grows with its names, but not at the
// cost of the line length: on a narrow terminal the rows still fit.
func TestIRQViewLongCategoryFitsWidth(t *testing.T) {
	v := totalView(t)
	v.Cur.Lookup("40").Category = "mlx5_core-ctrl-txrx-and-more"
	v.Cur.Lookup("41").Category = "mlx5_core-queue"
	for _, width := range []int{80, 100, 120} {
		out := New(testInfo(), Options{View: "irq", Width: width}).Frame(v)
		rows := tableRows(out, "4", "24", "40", "41", "42")
		if len(rows) != 5 {
			t.Fatalf("width %d: found %d rows:\n%s", width, len(rows), out)
		}
		for _, row := range rows {
			if n := utf8.RuneCountInString(row); n > width {
				t.Errorf("width %d: row is %d wide: %q", width, n, row)
			}
		}
		if !strings.Contains(out, "mlx5_core-queue  ") {
			t.Errorf("width %d: the shorter long name was cut:\n%s", width, out)
		}
	}
}

// --no-trunc shows the whole category in the IRQ view, like the other
// columns and like the isolation view.
func TestIRQViewNoTruncKeepsCategory(t *testing.T) {
	v := totalView(t)
	const long = "a_very_long_driver_name-ctrl-txrx"
	v.Cur.Lookup("40").Category = long
	out := New(testInfo(), Options{View: "irq", Width: 120, NoTrunc: true}).Frame(v)
	if !strings.Contains(out, long+"  0 ") {
		t.Errorf("--no-trunc cut the category %q:\n%s", long, out)
	}
}

// The actions of the isolation table take the width that the other columns
// leave, so a row with long values does not run past the terminal width.
func TestIsolationRowsFitWidth(t *testing.T) {
	v := rateView(t)
	if len(v.Leaks) == 0 {
		t.Fatal("no leaks in the test view")
	}
	var names []string
	for i := range v.Leaks {
		v.Leaks[i].Category = "mlx5_core-ctrl-txrx"
		v.Leaks[i].OnIsol = cpuset.ParseList("4,6")
		v.Leaks[i].Eff = cpuset.ParseList("0,2,4,6")
		v.Leaks[i].SMP = cpuset.ParseList("0,2,4,6-7")
		v.Leaks[i].Actions = "mlx5_comp12@pci:0000:5e:00.0, another-rather-long-action-name-to-fill-the-line"
		names = append(names, v.Leaks[i].Name)
	}
	for _, width := range []int{100, 120, 140} {
		out := New(testInfo(), Options{View: "isolation", Width: width}).Frame(v)
		rows := tableRows(out, names...)
		if len(rows) != len(names) {
			t.Fatalf("width %d: found %d rows for %d leaks:\n%s", width, len(rows), len(names), out)
		}
		for _, row := range rows {
			if n := utf8.RuneCountInString(row); n > width {
				t.Errorf("width %d: row is %d wide: %q", width, n, row)
			}
			if !strings.Contains(row, "mlx5_comp") {
				t.Errorf("width %d: no action left in %q", width, row)
			}
		}
	}
}

// ERR and MIS are system-wide counts: the ipi table must not show their
// value under C0, and the JSON marks them and gives no per-CPU list.
func TestSystemWideCounterNotUnderCPU0(t *testing.T) {
	before := strings.Replace(interruptsBefore, "ERR:          0", "ERR:         40", 1)
	after := strings.Replace(interruptsAfter, "ERR:          0", "ERR:         46", 1)
	v := model.Build(testInfo(), testSample(t, before, 0), testSample(t, after, 2*time.Second))

	for _, view := range []model.View{v, model.Build(testInfo(), model.Sample{}, testSample(t, after, 0))} {
		out := New(testInfo(), Options{View: "ipi", Width: 120}).Frame(view)
		var row string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "ERR") {
				row = line
			}
		}
		fields := strings.Fields(row)
		if len(fields) < 4 || fields[1] != "46" || !strings.Contains(row, "system-wide") {
			t.Errorf("ERR row = %q, want the total 46 and a system-wide note", row)
		}
		if len(fields) >= 4 && (fields[3] == "46" || fields[3] == "3") {
			t.Errorf("ERR row shows a value under C0: %q", row)
		}
	}

	core := New(testInfo(), Options{View: "core", Width: 120}).Frame(v)
	withoutERR := New(testInfo(), Options{View: "core", Width: 120}).Frame(rateView(t))
	if core[strings.Index(core, "── Per-CPU"):] != withoutERR[strings.Index(withoutERR, "── Per-CPU"):] {
		t.Errorf("the per-CPU table changes with ERR:\n%s\n--- without ERR ---\n%s", core, withoutERR)
	}

	data, err := JSON(testInfo(), v, SectionsForView("ipi"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		IPIs []struct {
			Name       string            `json:"name"`
			Total      uint64            `json:"total"`
			Rate       float64           `json:"rate"`
			SystemWide bool              `json:"system_wide"`
			PerCPU     []json.RawMessage `json:"per_cpu"`
		} `json:"ipis"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, ipi := range doc.IPIs {
		switch ipi.Name {
		case "ERR":
			if !ipi.SystemWide || ipi.Total != 46 || ipi.Rate != 3 || len(ipi.PerCPU) != 0 {
				t.Errorf("JSON ERR = %+v, want system_wide, total 46, rate 3, no per_cpu", ipi)
			}
		default:
			if ipi.SystemWide || len(ipi.PerCPU) != 8 {
				t.Errorf("JSON %s = system_wide %v with %d per_cpu entries", ipi.Name, ipi.SystemWide, len(ipi.PerCPU))
			}
		}
	}
}

// bigHostViews builds views of the 144-CPU capture as a live, isolated host
// would give them: with affinity masks, some of them long, IRQs that reach
// the isolated CPUs, and, in the second view, rates.
func bigHostViews(t *testing.T) (*sysinfo.Info, model.View, model.View) {
	t.Helper()
	path := filepath.Join("..", "irq", "testdata", "interrupts-144cpu.txt")
	take := func(at time.Duration, grow uint64) model.Sample {
		snap, err := irq.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		masks := []string{"0-1,36-37,72-73,108-109", "0-143", "2-35,38-71", "5", "0,2,4,6,8,10,12,14,16,18,20,22,24,26,28,30,32,34"}
		for i, q := range snap.IRQs {
			if q.Special {
				continue
			}
			q.EffAff = cpuset.ParseList(strconv.Itoa(snap.CPUList[i%len(snap.CPUList)]))
			q.SMPAff = cpuset.ParseList(masks[i%len(masks)])
			for c := range q.Counts {
				if (i+c)%7 == 0 {
					q.Counts[c] += grow * uint64(1+i%5)
					q.Total += grow * uint64(1+i%5)
				}
			}
		}
		return model.Sample{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(at), Snap: snap}
	}
	first := take(0, 0)
	info := sysinfo.Offline(first.Snap.CPUList, "6.12.0-264.28.1.el10_3.x86_64")
	info.Realtime = true
	info.Isolcpus = cpuset.ParseList("2-35,38-71,74-107,110-143")
	info.NohzFull = info.Isolcpus
	info.RcuNocbs = info.Isolcpus
	info.IrqAffinity = cpuset.ParseList("0-1,36-37,72-73,108-109")
	info.DefaultAff = info.IrqAffinity
	totals := model.Build(info, model.Sample{}, first)
	rates := model.Build(info, first, take(time.Second, 1500))
	return info, totals, rates
}

// No view writes a line that is longer than the output width, from 80
// columns up: not a table row, and not a header, legend or hint either.
// Table rows also keep their columns: no value is cut down to nothing.
func TestFramesFitWidth(t *testing.T) {
	info, totals, rates := bigHostViews(t)
	if len(rates.Leaks) == 0 || len(rates.IsolIPIs) == 0 {
		t.Fatal("the test views have no isolation findings")
	}
	smallTotals, smallRates := totalView(t), rateView(t)
	type host struct {
		name string
		info *sysinfo.Info
		view model.View
	}
	hosts := []host{
		{"144 CPUs, totals", info, totals}, {"144 CPUs, rates", info, rates},
		{"8 CPUs, totals", testInfo(), smallTotals}, {"8 CPUs, rates", testInfo(), smallRates},
	}
	for _, h := range hosts {
		for _, view := range []string{"all", "category", "core", "irq", "ipi", "isolation"} {
			for _, width := range []int{80, 100, 120, 200} {
				for _, opt := range []Options{
					{}, {Top: 5}, {Columns: 1}, {Height: 40}, {NoZero: true}, {CPUFilter: cpuset.ParseList("0-5,140")},
				} {
					opt.View, opt.Width = view, width
					out := New(h.info, opt).Frame(h.view)
					for _, line := range strings.Split(out, "\n") {
						if n := utf8.RuneCountInString(line); n > width {
							t.Errorf("%s, view %s, width %d, %+v: line is %d wide: %q", h.name, view, width, opt, n, line)
						}
						for _, field := range strings.Fields(line) {
							// "  … 12 more" is the note under a table cut by --top
							if field == "…" && !strings.HasPrefix(line, "  … ") {
								t.Errorf("%s, view %s, width %d: a value was cut to nothing: %q", h.name, view, width, line)
							}
						}
					}
					if t.Failed() {
						t.Fatalf("first failing frame:\n%s", out)
					}
				}
			}
		}
	}
}

// Below the width that the tables need, the header, the section titles and
// the legends still wrap to the width.
func TestHeaderAndLegendsWrapOnNarrowTerminal(t *testing.T) {
	info, _, rates := bigHostViews(t)
	for _, view := range []string{"all", "category", "core", "irq", "ipi", "isolation"} {
		for _, width := range []int{50, 60, 70} {
			out := New(info, Options{View: view, Width: width, Top: 3}).Frame(rates)
			lines := strings.Split(out, "\n")
			inHeader := true
			for i, line := range lines {
				if strings.HasPrefix(line, "──") {
					inHeader = false
				}
				legend := strings.HasPrefix(line, "──") || strings.HasPrefix(line, "* =") ||
					strings.HasPrefix(line, "  ! =") || strings.HasPrefix(line, "  Architectural") ||
					strings.HasPrefix(line, "  Fix") || strings.HasPrefix(line, "  Managed") ||
					// the wrapped rest of a section title, but not the column
					// header of the irq table, which starts with spaces too
					(i > 0 && strings.HasPrefix(lines[i-1], "──") && strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "  IRQ"))
				if !inHeader && !legend {
					continue
				}
				if n := utf8.RuneCountInString(line); n > width {
					t.Errorf("view %s, width %d: line is %d wide: %q", view, width, n, line)
				}
			}
		}
	}
}

// Without a second sample no rate is known. Every view then shows a dash in
// its rate column, not a zero that reads like a measured idle counter.
func TestUnknownRateIsADash(t *testing.T) {
	v := totalView(t)
	for view, row := range map[string]*regexp.Regexp{
		"category":  regexp.MustCompile(`(?m)^kernel +5 +3,384,603,951 +- `),
		"core":      regexp.MustCompile(`(?m)^ +0 +HK .* 3,112,265,265 +-  │`),
		"irq":       regexp.MustCompile(`(?m)^ +24 +nvme-queue .* -  +1,500,400  nvme0q0`),
		"ipi":       regexp.MustCompile(`(?m)^LOC +3\.4G +- +3\.1G`),
		"isolation": regexp.MustCompile(`(?m)^  LOC +- +3,392 `),
	} {
		out := New(testInfo(), Options{View: view, Width: 120}).Frame(v)
		if !row.MatchString(out) {
			t.Errorf("view %s: no row matching %s:\n%s", view, row, out)
		}
	}
	out := New(testInfo(), Options{View: "core", Width: 120, Columns: 2}).Frame(v)
	if !regexp.MustCompile(`(?m)^ +0 +HK .* 3\.1G +-  │`).MatchString(out) {
		t.Errorf("core view in columns: CPU 0 has no dash for its rate:\n%s", out)
	}
}

// A counter row that was read while a CPU went offline has one count less
// than the header has CPUs. It is shown with its total and a note, not as a
// system-wide count and not with its counts under the wrong CPUs.
func TestIPIViewRaggedRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "interrupts")
	text := "           CPU0       CPU1       CPU2       CPU3\n" +
		"LOC:       1010       3010       4010   Local timer interrupts\n" +
		"RES:          1          2          3          4   Rescheduling interrupts\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := irq.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info := sysinfo.Offline(snap.CPUList, "test")
	v := model.Build(info, model.Sample{}, model.Sample{Snap: snap})
	out := New(info, Options{View: "ipi", Width: 80}).Frame(v)
	if !regexp.MustCompile(`(?m)^LOC +8\.0k +-  per-CPU counts unknown \(CPU hotplug\)$`).MatchString(out) {
		t.Errorf("no note on the ragged LOC row:\n%s", out)
	}
	if !regexp.MustCompile(`(?m)^RES +10 +- +1 +2 +3 +4$`).MatchString(out) {
		t.Errorf("the aligned RES row lost its cells:\n%s", out)
	}
	b, err := JSON(info, v, SectionsForView("ipi"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		IPIs []struct {
			Name       string            `json:"name"`
			Total      uint64            `json:"total"`
			SystemWide bool              `json:"system_wide"`
			PerCPU     []json.RawMessage `json:"per_cpu"`
		} `json:"ipis"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if loc := doc.IPIs[0]; loc.Name != "LOC" || loc.Total != 8030 || loc.SystemWide || len(loc.PerCPU) != 0 {
		t.Errorf("JSON LOC = %+v", loc)
	}
	if res := doc.IPIs[1]; len(res.PerCPU) != 4 {
		t.Errorf("JSON RES = %+v", res)
	}
}

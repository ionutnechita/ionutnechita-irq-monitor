// Package irq parses /proc/interrupts and the per-IRQ sysfs/procfs affinity
// files into a structured, sampleable model.
package irq

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/IonutNechita/irq-monitor/internal/cpuset"
)

// IRQ is one row of /proc/interrupts together with its affinity metadata.
type IRQ struct {
	Num     int    // numeric IRQ number, or -1 for special rows (NMI, LOC, ...)
	Name    string // "61" for numeric, or the label ("NMI") for special rows
	Special bool   // true for the non-numeric architectural counters
	// SystemWide marks a special row that is one count for the whole system
	// (ERR, MIS) instead of one per CPU. Counts then holds that single value,
	// which belongs to no CPU although it is printed in the first column.
	SystemWide bool
	// Ragged marks a per-CPU row with more or fewer counts than the header
	// has CPU columns. The kernel writes each row for the CPUs online at
	// that moment, so this happens when a CPU goes on- or offline while the
	// table is read. Which count belongs to which CPU is then unknown:
	// Counts is empty and only Total is kept.
	Ragged    bool
	Chip      string // controller, e.g. "IR-PCI-MSIX-0000:03:00.0"
	HWIRQ     string // hwirq + trigger, e.g. "1-edge"
	Actions   []string
	Category  string
	Counts    []uint64 // per-column counts, aligned with Snapshot.CPUList
	Total     uint64
	SMPAff    cpuset.Set // /proc/irq/N/smp_affinity_list (requested)
	EffAff    cpuset.Set // /proc/irq/N/effective_affinity_list (actual delivery)
	Node      int        // /proc/irq/N/node, or -1
	affLoaded bool
}

// ActionStr renders the action list as a comma-joined string.
func (q *IRQ) ActionStr() string { return strings.Join(q.Actions, ", ") }

// Snapshot is a single read of the interrupt subsystem at a point in time.
type Snapshot struct {
	CPUList []int // CPU number for each count column, in order
	IRQs    []*IRQ
	Ragged  bool // some row is ragged, see IRQ.Ragged
	byKey   map[string]*IRQ
}

// Lookup returns the IRQ with the given key (numeric string or special label).
func (s *Snapshot) Lookup(key string) *IRQ { return s.byKey[key] }

// PerCPUTotal sums every IRQ count for each column, returning a slice aligned
// with CPUList.
func (s *Snapshot) PerCPUTotal() []uint64 {
	out := make([]uint64, len(s.CPUList))
	for _, q := range s.IRQs {
		if q.SystemWide {
			continue
		}
		for i, c := range q.Counts {
			if i < len(out) {
				out[i] += c
			}
		}
	}
	return out
}

// Read parses the live /proc/interrupts. When withAffinity is true it also
// reads the per-IRQ affinity files (skippable for speed on hosts with thousands
// of IRQs). PCI driver names are resolved from the local sysfs.
func Read(withAffinity bool) (*Snapshot, error) {
	open := func() (io.ReadCloser, error) { return os.Open("/proc/interrupts") }
	return readStable(open, readOpts{affinity: withAffinity, sysfs: true})
}

// readAttempts is how often a live table is read before a ragged one is
// accepted.
const readAttempts = 3

// readStable parses the table that open returns. A table with ragged rows
// was read while a CPU went on- or offline; it is read again, up to
// readAttempts times in all.
func readStable(open func() (io.ReadCloser, error), opt readOpts) (*Snapshot, error) {
	var s *Snapshot
	for attempt := 0; attempt < readAttempts; attempt++ {
		f, err := open()
		if err != nil {
			return nil, err
		}
		s, err = parse(f, opt)
		f.Close()
		if err != nil || !s.Ragged {
			return s, err
		}
	}
	return s, nil
}

// ReadFile parses a /proc/interrupts capture saved from another host. It never
// touches local sysfs — no per-IRQ affinity and no PCI driver lookup, since
// those would describe the wrong machine — so categories come purely from the
// capture's chip/action text. A leading shell-command line (e.g. an echoed
// "cat /proc/interrupts") before the CPU header is tolerated.
func ReadFile(path string) (*Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s, err := parse(f, readOpts{affinity: false, sysfs: false})
	if err != nil {
		return nil, err
	}
	if len(s.CPUList) == 0 {
		return nil, fmt.Errorf("%s: no CPU header found (not a /proc/interrupts capture?)", path)
	}
	return s, nil
}

// readOpts controls how a source is parsed. sysfs is true only for a live read
// of the local host; an offline capture sets both fields false.
type readOpts struct {
	affinity bool // read /proc/irq/N/* affinity files
	sysfs    bool // resolve PCI driver names via local sysfs
}

// parse reads interrupt data from r. It skips any leading lines until the
// "CPU0 CPU1 ..." header, then parses one IRQ per remaining line.
func parse(r io.Reader, opt readOpts) (*Snapshot, error) {
	s := &Snapshot{byKey: map[string]*IRQ{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for {
		if !sc.Scan() {
			return s, sc.Err()
		}
		if cpus := parseHeader(sc.Text()); len(cpus) > 0 {
			s.CPUList = cpus
			break
		}
	}
	nCPU := len(s.CPUList)

	for sc.Scan() {
		q := parseLine(sc.Text(), nCPU, opt.sysfs)
		if q == nil {
			continue
		}
		if opt.affinity && !q.Special {
			loadAffinity(q)
		} else {
			q.SMPAff = cpuset.New()
			q.EffAff = cpuset.New()
			q.Node = -1
		}
		s.IRQs = append(s.IRQs, q)
		s.byKey[q.Name] = q
		s.Ragged = s.Ragged || q.Ragged
	}
	return s, sc.Err()
}

// parseHeader extracts CPU column numbers from the "CPU0 CPU1 ..." header.
func parseHeader(line string) []int {
	var cpus []int
	for _, tok := range strings.Fields(line) {
		if n, ok := strings.CutPrefix(tok, "CPU"); ok {
			if v, err := strconv.Atoi(n); err == nil {
				cpus = append(cpus, v)
			}
		}
	}
	return cpus
}

// parseLine parses one data row. The leading label ends at the first ':'.
// Following that, the consecutive integer tokens are the counts, one per CPU
// of the header unless the row is system-wide or ragged; the remainder is
// the chip / hwirq / action description.
func parseLine(line string, nCPU int, sysfs bool) *IRQ {
	colon := strings.IndexByte(line, ':')
	if colon <= 0 {
		return nil
	}
	label := strings.TrimSpace(line[:colon])
	if label == "" || strings.ContainsAny(label, " \t") {
		return nil
	}
	fields := strings.Fields(line[colon+1:])

	q := &IRQ{Num: -1, Name: label, Node: -1}
	if n, err := strconv.Atoi(label); err == nil {
		q.Num = n
	} else {
		q.Special = true
	}

	i := 0
	for i < len(fields) {
		v, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			break
		}
		q.Counts = append(q.Counts, v)
		q.Total += v
		i++
	}
	rest := fields[i:]

	// Every row of the table has at least one count. A line without any is
	// something else that happens to contain a colon, such as a shell prompt
	// pasted along with the capture.
	if len(q.Counts) == 0 {
		return nil
	}

	if q.Special {
		// A single count on a host with several CPUs is one for the whole
		// system. On a single-CPU host only the name tells.
		q.SystemWide = systemWideRows[label] || (len(q.Counts) == 1 && nCPU > 1)
	}
	if !q.SystemWide && len(q.Counts) != nCPU {
		q.Ragged = true
		q.Counts = nil
	}

	if q.Special {
		q.Chip = "kernel"
		q.Category = "kernel"
		if len(rest) > 0 {
			q.Actions = []string{strings.Join(rest, " ")}
		}
		return q
	}

	if len(rest) > 0 {
		q.Chip = rest[0]
	}
	if len(rest) > 1 {
		q.HWIRQ = rest[1]
	}
	actions := 2
	// x86 prints hwirq and trigger as one token ("2-edge"); architectures
	// built with GENERIC_IRQ_SHOW_LEVEL (arm64, riscv, ...) print them as two
	// ("27 Level"). Keep the trigger with the hwirq, not with the action.
	if len(rest) > 2 && isNumber(rest[1]) && (rest[2] == "Level" || rest[2] == "Edge") {
		q.HWIRQ = rest[1] + " " + rest[2]
		actions = 3
	}
	if len(rest) > actions {
		// Actions may be comma-separated within the remaining text.
		q.Actions = splitActions(strings.Join(rest[actions:], " "))
	}
	q.Category = Categorize(q.Chip, q.Actions, sysfs)
	return q
}

// systemWideRows are the rows of /proc/interrupts that the kernel prints as
// one count for the whole system: "ERR" and "MIS" on x86, "Err" on arm.
var systemWideRows = map[string]bool{"ERR": true, "MIS": true, "Err": true}

func isNumber(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

func splitActions(s string) []string {
	var out []string
	for _, a := range strings.Split(s, ",") {
		a = strings.TrimSpace(a)
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}

func loadAffinity(q *IRQ) {
	if q.Num < 0 {
		return
	}
	base := "/proc/irq/" + strconv.Itoa(q.Num) + "/"
	q.SMPAff = cpuset.ParseList(readTrim(base + "smp_affinity_list"))
	q.EffAff = cpuset.ParseList(readTrim(base + "effective_affinity_list"))
	if q.EffAff.Empty() {
		q.EffAff = q.SMPAff
	}
	if n, err := strconv.Atoi(readTrim(base + "node")); err == nil {
		q.Node = n
	}
	q.affLoaded = true
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

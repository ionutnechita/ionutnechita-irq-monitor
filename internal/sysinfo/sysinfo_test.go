package sysinfo

import (
	"testing"

	"github.com/IonutNechita/irq-monitor/internal/cpuset"
)

func TestCmdlineParam(t *testing.T) {
	const cmdline = "BOOT_IMAGE=/vmlinuz-6.12.0 root=/dev/mapper/root ro isolcpus=managed_irq,domain,2-7 " +
		"nohz_full=2-7 rcu_nocbs=2-7 irqaffinity=0-1 quiet xisolcpus=9 nosmt"
	cases := []struct{ key, want string }{
		{"isolcpus", "managed_irq,domain,2-7"},
		{"nohz_full", "2-7"},
		{"rcu_nocbs", "2-7"},
		{"irqaffinity", "0-1"},
		{"root", "/dev/mapper/root"},
		// Flags without a value and absent keys yield "".
		{"quiet", ""},
		{"nosmt", ""},
		{"missing", ""},
		// A key must match the whole parameter name, not its tail.
		{"cpus", ""},
	}
	for _, c := range cases {
		if got := cmdlineParam(cmdline, c.key); got != c.want {
			t.Errorf("cmdlineParam(%q) = %q, want %q", c.key, got, c.want)
		}
	}
	if got := cmdlineParam("", "isolcpus"); got != "" {
		t.Errorf("empty cmdline: got %q", got)
	}
}

func TestParseIsolcpus(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "-"},
		{"2-7", "2-7"},
		{"0-3,8,10-11", "0-3,8,10-11"},
		{"managed_irq,2-7", "2-7"},
		{"managed_irq,domain,2-7", "2-7"},
		{"domain,managed_irq,2-3,6-7", "2-3,6-7"},
		{"nohz,domain,1", "1"},
		{"managed_irq,domain,", "-"},
		{"domain", "-"},
		{"managed_irq,0-15:2/8", "0-1,8-9"},
	}
	for _, c := range cases {
		if got := parseIsolcpus(c.in).String(); got != c.want {
			t.Errorf("parseIsolcpus(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestAtoiSafe(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"0", 0}, {"7", 7}, {"143", 143},
		{"", -1}, {"-1", -1}, {"1a", -1}, {" 1", -1}, {"node", -1},
	}
	for _, c := range cases {
		if got := atoiSafe(c.in); got != c.want {
			t.Errorf("atoiSafe(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func testInfo() *Info {
	return &Info{
		OnlineCPUs: cpuset.ParseList("0-7"),
		Isolcpus:   cpuset.ParseList("4-7"),
		NohzFull:   cpuset.ParseList("4-6"),
		RcuNocbs:   cpuset.ParseList("4-5"),
		CPUNode:    map[int]int{0: 0, 1: 0, 4: 1},
		CoreID:     map[int]int{0: 0, 4: 0, 1: 1},
		Sibling: map[int]cpuset.Set{
			0: cpuset.ParseList("4"),
			4: cpuset.ParseList("0"),
			1: cpuset.New(),
		},
	}
}

func TestRolesAndFlags(t *testing.T) {
	info := testInfo()

	if got := info.Housekeeping().String(); got != "0-3" {
		t.Errorf("Housekeeping = %s", got)
	}
	cases := []struct {
		cpu   int
		role  string
		flags string
	}{
		{0, "HK", "..."},
		{4, "ISOL", "inr"},
		{6, "ISOL", "in."},
		{7, "ISOL", "i.."},
		{99, "HK", "..."},
	}
	for _, c := range cases {
		if got := info.RoleOf(c.cpu).String(); got != c.role {
			t.Errorf("RoleOf(%d) = %s, want %s", c.cpu, got, c.role)
		}
		if got := info.Flags(c.cpu); got != c.flags {
			t.Errorf("Flags(%d) = %q, want %q", c.cpu, got, c.flags)
		}
	}
}

func TestTopologyLookups(t *testing.T) {
	info := testInfo()

	if info.NodeOf(4) != 1 || info.NodeOf(0) != 0 || info.NodeOf(3) != -1 {
		t.Errorf("NodeOf: %d %d %d", info.NodeOf(4), info.NodeOf(0), info.NodeOf(3))
	}
	if info.CoreOf(4) != 0 || info.CoreOf(1) != 1 || info.CoreOf(3) != -1 {
		t.Errorf("CoreOf: %d %d %d", info.CoreOf(4), info.CoreOf(1), info.CoreOf(3))
	}
	if !info.HasSMT(0) || !info.HasSMT(4) || info.HasSMT(1) || info.HasSMT(3) {
		t.Error("HasSMT wrong")
	}

	// CPUClass is only meaningful on hybrid hosts.
	if got := info.CPUClass(0); got != "" {
		t.Errorf("CPUClass on a uniform host = %q", got)
	}
	info.Hybrid = true
	info.PCores = cpuset.ParseList("0-3")
	info.ECores = cpuset.ParseList("4-7")
	if info.CPUClass(0) != "P" || info.CPUClass(5) != "E" || info.CPUClass(9) != "" {
		t.Errorf("CPUClass: %q %q %q", info.CPUClass(0), info.CPUClass(5), info.CPUClass(9))
	}
}

func TestOffline(t *testing.T) {
	info := Offline([]int{0, 1, 2, 5}, "(capture x)")

	if info.Kernel != "(capture x)" || info.MaxCPU != 5 || info.OnlineCPUs.String() != "0-2,5" {
		t.Errorf("Kernel/MaxCPU/OnlineCPUs = %q/%d/%s", info.Kernel, info.MaxCPU, info.OnlineCPUs)
	}
	if got := info.Housekeeping().String(); got != "0-2,5" {
		t.Errorf("Housekeeping = %s", got)
	}
	for _, cpu := range []int{0, 5} {
		if info.RoleOf(cpu) != RoleHousekeeping || info.Flags(cpu) != "..." ||
			info.NodeOf(cpu) != -1 || info.CoreOf(cpu) != -1 || info.HasSMT(cpu) || info.CPUClass(cpu) != "" {
			t.Errorf("CPU %d is not neutral in an offline Info", cpu)
		}
	}
	if info.Realtime || info.Hybrid || !info.Isolcpus.Empty() || !info.DefaultAff.Empty() {
		t.Errorf("offline Info carries host state: %+v", info)
	}

	empty := Offline(nil, "none")
	if empty.MaxCPU != -1 || !empty.OnlineCPUs.Empty() {
		t.Errorf("empty capture: MaxCPU = %d, OnlineCPUs = %s", empty.MaxCPU, empty.OnlineCPUs)
	}
}

// Collect reads the live host. Whatever the machine, every online CPU must
// be accounted for and the derived sets must stay inside the online set.
func TestCollect(t *testing.T) {
	info := Collect()
	if info.OnlineCPUs.Empty() {
		t.Skip("no /sys/devices/system/cpu/online on this host")
	}
	if !info.OnlineCPUs.Contains(info.MaxCPU) {
		t.Errorf("MaxCPU %d is not online (%s)", info.MaxCPU, info.OnlineCPUs)
	}
	if info.Kernel == "" || info.Cmdline == "" {
		t.Errorf("Kernel = %q, Cmdline = %q", info.Kernel, info.Cmdline)
	}
	if extra := info.Housekeeping().Sub(info.OnlineCPUs); !extra.Empty() {
		t.Errorf("housekeeping CPUs %s are not online", extra)
	}
	for _, cpu := range info.OnlineCPUs.Slice() {
		if _, ok := info.Sibling[cpu]; !ok {
			t.Errorf("no sibling entry for online CPU %d", cpu)
		}
	}
}

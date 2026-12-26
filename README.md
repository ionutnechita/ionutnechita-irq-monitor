# irq-monitor

A live, **dependency-free** (pure Go stdlib) interrupt monitor for Linux, built
for debugging and tuning IRQ placement on real-time / NUMA / network servers.

It answers, at a glance:

- How many interrupts each **CPU core** takes, and the rate/sec right now.
- How interrupts break down **by driver/device category** (e.g. `ice` 200 vectors,
  `nvme` 64 vectors, `i40e`, `iavf`, `mlx5_core`).
- Which cores are **isolated** (`isolcpus`) or carry `nohz_full` / `rcu_nocbs`,
  so you can spot interrupts that still land on cores that should be quiet.
- Per-IRQ **requested vs effective affinity** — to catch masks that don't take
  effect or vectors pinned to the wrong core.

## Requirements

- Linux (reads `/proc` and `/sys`; x86 and arm64 `/proc/interrupts` layouts are
  understood)
- Go 1.26+ to build

No root is needed: everything it reads is world-readable.

## Build

```sh
go build -o irq-monitor .
```

No modules to download — it only uses the standard library, so it builds on an
air-gapped box.

## Usage

```
irq-monitor [flags]
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--live` | off | continuous dashboard, refresh until Ctrl-C |
| `--interval` | `1s` | sample window for rates (`0` = instant snapshot, no rates) |
| `--view` | `all` | `all` \| `category` \| `core` \| `irq` \| `ipi` \| `isolation` (alias `isol`) |
| `--filter` | — | comma list of categories to keep, e.g. `ice,i40e,nvme` |
| `--cpu` | — | restrict to CPUs (list form), e.g. `12-14,0`; an unparsable list is an error |
| `--top` | `40` | max rows in the `irq` and `isolation` views (`0` = all) |
| `--no-zero` | off | hide rows with zero interrupts |
| `--no-trunc` | off | do not truncate long columns (`EFFECTIVE CPUS`, affinity masks, `ACTIONS`) |
| `--no-affinity` | off | skip per-IRQ affinity reads (faster on huge IRQ counts) |
| `--no-color` | off | disable ANSI colors (also off automatically when stdout is not a terminal) |
| `--json` | off | machine-readable output |
| `--width` | auto | output width: terminal width, else `$COLUMNS`, else 120 |
| `--columns` | `0` | `core` view: fold the per-CPU table into N columns (`0` = fit the terminal height, `1` = single, max 8) |
| `--from` | — | analyse a saved `/proc/interrupts` capture from another host (one-shot, no rates, no local sysfs) |

Flags can be written with one or two dashes. Invalid `--view` or `--cpu`
values exit with status 2; a read error exits with status 1.

With `--live --json` the tool writes one JSON document per interval to
stdout, without any screen control sequences, so the stream can be piped into
`jq` or a collector. The first document has `"has_rate": false`.

### JSON output

`--json` prints one object. The header fields (`kernel`, `realtime`,
`online_cpus`, `isolcpus`, `nohz_full`, `rcu_nocbs`, `housekeeping`,
`interval_sec`, `has_rate`, `total_irqs`, `grand_total`, `grand_rate`) are
always present; rates are 0 while `has_rate` is false. The sections are:

| Field | Table view | Present | Content of each entry |
|-------|------------|---------|-----------------------|
| `categories` | `category` | always | `name`, `num_irqs`, `total`, `rate`, `effective_cpus`, `hot_cpu` |
| `cores` | `core` | always | `cpu`, `role`, `flags`, `class`, `core_id`, `smt`, `node`, `active_irqs`, `affinity_irqs`, `total`, `rate` |
| `irqs` | `irq` | `--view irq` or `all` | `irq`, `category`, `effective_affinity`, `smp_affinity`, `node`, `total`, `rate`, `chip`, `actions` |
| `ipis` | `ipi` | always | `name`, `description`, `total`, `rate`, and with `--view ipi` or `all` also `per_cpu`: a list of `cpu`, `total`, `rate` |
| `isolation_leaks` | `isolation` | when there are any | `irq`, `category`, `on_isolcpus`, `effective_affinity`, `smp_affinity`, `isol_total`, `isol_rate`, `firing`, `managed`, `actions` |
| `isolation_ipis` | `isolation` | when there are any | `name`, `description`, `isol_total`, `isol_rate`: the part of a kernel counter that lands on isolated CPUs |

`ipis` holds the non-numeric rows of `/proc/interrupts` (LOC, RES, CAL, TLB,
NMI, ...) in file order. Rows that are a single system-wide count rather than
one count per CPU (`ERR`, `MIS`) have `"system_wide": true` and no `per_cpu`.
Such a count belongs to no CPU: it is part of the `kernel` category and of the
grand total, but not of any entry of `cores`, and the `ipi` table shows it
without per-CPU cells. `--filter`, `--cpu`, `--top` and `--no-zero` shape the
tables only; the JSON is not filtered.

```sh
# local timer rate on CPU 12
irq-monitor --json --view ipi | jq '.ipis[] | select(.name == "LOC") | .per_cpu[] | select(.cpu == 12) | .rate'
```

### Examples

```sh
irq-monitor --live                          # continuous dashboard
irq-monitor --view category                 # aggregate by driver
irq-monitor --view core --no-zero           # per-CPU load, skip idle cores
irq-monitor --view core --columns 3         # fold a long CPU list into 3 columns
irq-monitor --view irq --filter ice --top 50    # busiest ice vectors
irq-monitor --cpu 12-14 --view irq          # what still fires on isolated cores
irq-monitor --view ipi                      # per-CPU timer/IPI matrix
irq-monitor --view ipi --cpu 12-14          # isolation health on isolated cores
irq-monitor --view isolation                # which IRQs reach isolcpus + fix commands
irq-monitor --json --interval 2s            # 2s rate window, JSON
irq-monitor --live --json | jq .grand_rate  # stream of JSON documents
irq-monitor --from irq.txt --view ipi       # analyse a capture from another host
```

`--filter` matches either a full category (`iavf-mbx`) or the base driver
(`ice` selects `ice-queue`, `ice-ctrl`, `ice-ctrl-txrx`).

### Offline captures (`--from`)

On a remote host, save the table and analyse it anywhere:

```sh
cat /proc/interrupts > irq.txt          # on the target host
irq-monitor --from irq.txt --view category   # later, on your machine
```

A capture is a single point in time, so there are no per-second rates, and
isolation/NUMA/driver names are *not* read from the local `/sys` (which would
describe the wrong machine) — categories come straight from the capture's
chip/action text. A leading echoed `cat /proc/interrupts` line and shell
prompts pasted around the table are tolerated. Without affinity data, `--cpu`
in the `irq` view selects IRQs by the CPUs they have fired on.

## What the columns mean

**Per-CPU view**

- `ROLE` — `HK` (housekeeping) or `ISOL` (in `isolcpus`).
- `FLAGS` — `i`=isolcpus, `n`=nohz_full, `r`=rcu_nocbs (`.` when unset).
- `TYPE` — `P`/`E` on Intel hybrid hosts, `ht` when the CPU has an SMT sibling,
  `-` otherwise.
- `CORE` — physical core id; logical CPUs sharing a `CORE` are SMT siblings, so
  you can spot two hot IRQs colliding on one physical core's threads.
- `NODE` — NUMA node of the CPU.
- `ACT` — number of IRQs with non-zero lifetime count on this CPU.
- `AFF` — number of IRQs whose **effective** affinity targets this CPU.
- `TOTAL` / `RATE/s` — lifetime count and current rate; the rate is `-` when there is none to show (`--interval 0`, `--from`).

**Category view**

Categories are the bound driver/device, split by IRQ **function** when it can be
recognized from the action name, so NIC vectors separate data-plane from control-
plane: `ice-queue` / `ice-ctrl`, `iavf-queue` / `iavf-mbx`, `i40e-queue`,
`mlx5_core-queue`, `nvme-queue`, etc. (`queue` = TxRx / completion vectors,
`ctrl` = adminq / OICR / misc / async, `mbx` = VF mailbox).

- `EFFECTIVE CPUS` — union of effective affinity across the category's IRQs.
- `HOTCPU` — the CPU that took the most of the category's interrupts in the
  last sample (`-` without a rate sample or when the category was idle).

**IRQ view**

- `EFF` — `/proc/irq/N/effective_affinity_list` (where it actually fires).
- `SMP_AFF` — `/proc/irq/N/smp_affinity_list` (what was requested). A mismatch,
  or an `EFF` that lands on an isolated core, is usually what you're hunting.
- Lists real device IRQs only; the architectural counters (`LOC`/`RES`/`CAL`/…)
  have no affinity and live in `--view ipi`.

**IPI view** (`--view ipi`)

The architectural per-CPU counters from the bottom of `/proc/interrupts`
(`LOC` local timer, `RES` reschedule IPI, `CAL` function-call IPI, `TLB`
shootdown, `NMI`, `PMI`, `IWI`, …) shown as a CPU matrix. Isolated CPUs are
marked `*` and colored. This is the fastest way to confirm `nohz_full` is
quiescing the tick (`LOC` ≈ 0) and that no stray reschedule / function-call
IPIs land on isolated cores. Cells show rate/s with `--interval > 0`, or
lifetime totals with `--interval 0`. On many-core hosts (e.g. 144-core servers)
the matrix auto-wraps to the terminal width into stacked CPU blocks; use `--cpu`
to focus on specific cores. Terminal width is detected automatically (TIOCGWINSZ)
and tracked across resizes in `--live`.

**Width.** From 80 columns up every line fits the width: long values are cut
with `…` (unless `--no-trunc`), and the header and legend lines wrap. Below
80 columns the header and legends still wrap, but the tables keep their
minimum columns and their rows are longer than the terminal. An explicit
`--columns N` is used as given and needs about 47 characters per column;
`--columns 0` only folds into as many columns as fit.

**Isolation view** (`--view isolation`)

Turns the manual "compare each IRQ's affinity against `isolcpus`" into a verdict.
It lists every steerable device IRQ whose effective affinity reaches an isolated
CPU (`ON-ISOL`), or that is actively firing there (marked `!`, sorted first),
with the per-isolated-core rate (`ISOL/s`) and lifetime count (`ISOL-TOTAL`). It
then prints ready-to-run `echo … > /proc/irq/N/smp_affinity_list` commands to
fence them onto the housekeeping set, and the persistent `irqaffinity=` boot
option. Kernel-managed per-CPU IRQs (nvme/NIC queues pinned to a single core,
marked `M`) are split out — a userspace re-mask is rejected with `-EIO`, so they
are pointed at `isolcpus=managed_irq,<isol>` instead. A final section reports the
architectural counters (`LOC`/`RES`/`CAL`/…) still landing on isolated cores —
those affinity can't move; only `nohz_full` / `rcu_nocbs` quiesce them. A host
with no `isolcpus=` reports nothing to fix.

## Data sources

- `/proc/interrupts` — counts, controller chip, hwirq, action names. The
  kernel writes each row for the CPUs online at that moment, so a read that
  overlaps a CPU going on- or offline has rows with one count more or less
  than the header has CPUs. A live read is then taken again (up to three
  times). A row that still does not match, also in a `--from` capture,
  keeps its total but is counted for no CPU and gets no rate, and the `ipi`
  table marks it `per-CPU counts unknown (CPU hotplug)`.
- `/proc/irq/N/{smp_affinity_list,effective_affinity_list,node}` — affinity.
- `/proc/cmdline` — `isolcpus` / `nohz_full` / `rcu_nocbs` / `irqaffinity`.
- `/proc/irq/default_smp_affinity` — default mask.
- `/sys/devices/system/cpu/cpuN/topology/{core_id,thread_siblings_list}` — SMT
  sibling pairing; `/sys/devices/cpu_core/cpus` + `/sys/devices/cpu_atom/cpus`
  for Intel P/E hybrid detection.
- `/sys/devices/system/{cpu,node}` — online CPUs and NUMA topology.
- `/sys/bus/pci/devices/<BDF>/driver` — resolves a vector's chip BDF to its
  driver name (`ice`, `i40e`, `iavf`, `mlx5_core`, `nvme`, …).
- `/proc/version`, `/sys/kernel/realtime` — `PREEMPT_RT` detection.

## Layout

```
main.go                       flags, sampling loop, dispatch
internal/cpuset/              CPU list ("0-3,12-14") and hex mask parsing
internal/sysinfo/             topology, NUMA, isolation knobs, RT detection
internal/irq/                 /proc/interrupts + affinity parsing, categorization
internal/model/               aggregation into category/core views + rate deltas
internal/ui/                  ANSI rendering, live loop, JSON output
```

## Development

```sh
gofmt -l .        # must print nothing
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go test ./...
```

The tests need no special hardware or privileges. The parser is checked
against a real 144-CPU capture (`internal/irq/testdata/`), and every view is
compared with golden files under `internal/ui/testdata/`. After an intended
change to the output, regenerate them with `go test ./internal/ui -update`
and review the diff.

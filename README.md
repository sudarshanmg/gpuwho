# gpuwho

**Which processes are using your GPU?** A `top` for the GPU on Linux, per process and per engine, for Intel, AMD and other DRM drivers. One static binary, no dependencies, no root needed for your own processes.

<p align="center"><img src="docs/demo.gif" alt="gpuwho's live view: Hyprland, Firefox's video decoder and glxgears using the render and video engines" width="100%"></p>

When your laptop's fan spins up, you want to know *which* process is doing it, and on *which* engine. gpuwho reads the per-client counters your kernel's GPU driver already publishes and shows each process's share of every engine the driver reports, as a live table or as JSON. See [how it compares](#compared-with-other-tools) with `nvtop`, `intel_gpu_top` and `amdgpu_top`.

```
i915  0000:00:02.0                                         every 1s
  render         ██████████████░░░░░░░░░░░░░░░░░░░░░░░░░░  35.1%
  copy           ░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░   0.0%
  video          ██░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░   5.0%
  video-enhance  ░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░   0.0%

    PID  PROCESS             GPU  render    copy   video video-enhance      MEM
    656  Hyprland          28.9%   28.9%    0.0%    0.0%          0.0%     387M
   7735  firefox            5.1%    5.1%    0.0%    0.0%          0.0%     315M
   8158  RDD Process        5.0%    0.0%    0.0%    5.0%          0.0%     288M
   1278  kitty              1.0%    1.0%    0.0%    0.0%          0.0%     130M
```

## Install

**From a release** (Linux, amd64 or arm64):

```sh
curl -sL https://github.com/sudarshanmg/gpuwho/releases/latest/download/gpuwho_linux_amd64.tar.gz | tar xz gpuwho
sudo install gpuwho /usr/local/bin/
```

**With Go** (1.22 or newer):

```sh
go install github.com/sudarshanmg/gpuwho@latest
```

This puts `gpuwho` in `$(go env GOPATH)/bin` (usually `~/go/bin`). If your shell says `command not found`, add that folder to your `PATH`:

```sh
echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.bashrc && source ~/.bashrc
```

## Use

```sh
gpuwho                 # live view, refreshed every second (Ctrl+C to quit)
gpuwho --once          # one table, then exit (also what you get when piped)
gpuwho -i 250ms        # sample faster
gpuwho --active        # hide processes that didn't use the GPU
gpuwho -p 1234,5678    # only these PIDs
gpuwho --json -n 10    # ten samples as JSON lines, for scripts and dashboards
sudo gpuwho            # include other users' processes
```

| Column | Meaning |
|---|---|
| **GPU** | the process's busiest engine, as a share of that engine |
| **render / copy / video / gfx / …** | share of each engine over the interval; columns follow your driver's engine names |
| **MEM** | GPU memory resident for the process, summed over regions |

### JSON

```json
{"time":"…","devices":[{"driver":"i915","pdev":"0000:00:02.0","engines":[{"name":"render","percent":35.1}]}],
 "processes":[{"pid":656,"name":"Hyprland","percent":28.9,"engines":[…],"resident_bytes":405798912}],"hidden_processes":0}
```

## Supported drivers

Anything that implements the kernel's [DRM client usage stats](https://docs.kernel.org/gpu/drm-usage-stats.html):

| Vendor | Drivers |
|---|---|
| Intel | `i915`, `xe` |
| AMD | `amdgpu` |
| Arm and mobile | `msm` (Adreno), `panfrost`, `panthor` (Mali), `v3d` (Raspberry Pi) |

Tested on `i915` (Intel Iris Xe). The `amdgpu` and `xe` formats, including cycle-based counters, are covered by the test suite; reports from other hardware are very welcome.

NVIDIA's proprietary driver doesn't publish these counters; use `nvidia-smi` or `nvtop` there.

## Compared with other tools

The same kernel counters feed other good tools. Pick by what you need:

| Tool | Per-process detail | Drivers | Best for |
|---|---|---|---|
| [`nvtop`](https://github.com/Syllo/nvtop) | GPU, ENC and DEC per process | NVIDIA, AMD, Intel, Adreno, Mali, v3d and more | A full dashboard: clocks, temperatures, power, history graphs. Its JSON snapshots cover devices, not processes. |
| [`intel_gpu_top`](https://gitlab.freedesktop.org/drm/igt-gpu-tools) | Every engine class per client | Intel `i915`, `xe` | Intel GPUs, with frequency, power and RC6 alongside the client list. |
| [`amdgpu_top`](https://github.com/Umio-Yasuno/amdgpu_top) | Per process, plus AMD-specific blocks | AMD `amdgpu` | The deepest view of an AMD GPU, including hardware counters and sensors. |
| gpuwho | Every engine the driver reports, per process | Any driver with DRM client usage stats | One static binary with no libraries, per-process JSON lines, and plain output for scripts. It shows no clocks, temperatures or power. |

## How it works

The kernel exposes one block of counters per GPU client in `/proc/<pid>/fdinfo/<fd>`:

```
drm-driver:            i915
drm-client-id:         17
drm-engine-render:     35150521328 ns
drm-engine-capacity-video: 2
drm-resident-system0:  134740 KiB
```

gpuwho reads them twice, one interval apart. For each engine, the usage is the busy time gained in the interval divided by the interval and by the engine's capacity (the number of hardware units of that type). Drivers that count cycles instead (`xe`, `panthor`) report cycles against a running total, and gpuwho uses that ratio. Some details that matter:

- **One client, counted once.** A process often holds several file descriptors for the same GPU client, and children inherit them. gpuwho keys clients by device and client id and gives each one to the lowest PID holding it.
- **New clients start at 0%.** A client's counters hold its whole lifetime, so a process that appears mid-interval isn't shown as a spike.
- **Your own processes need no privileges.** Reading another user's `fdinfo` needs root; gpuwho tells you how many processes it couldn't read.

## Building

```sh
go test ./...
go build -o gpuwho .
```

## License

MIT

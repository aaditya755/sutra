# Sutra load and recovery benchmarks

[Mac and Windows recovery report](results/2026-12-14-15/report.md) · [Mac phase data](results/2026-12-14-15/mac.csv)

Run `python3 benchmarks/combined.py` to verify 10,605,650 completions across 1,161 phases. The report separates recovery outcomes from throughput and lists the limits of each trial.

## Windows beta.2

[Read the Windows beta.2 report](results/v0.1.0-beta.2/report.md) / [Download phase data](results/v0.1.0-beta.2/phases.csv)

Run `python benchmarks/tally.py` to check the published totals without Docker. New benchmark runs write to the ignored `benchmarks/local/` directory so they cannot overwrite the published snapshot.

## Extended mixed load

The initial run hit the Windows memory reserve during window three. The first two 30-minute windows at 24 workflows/s completed 86,400 workflows in total. L9 reached 100,000 parked runs, but the 100/s probes failed the capacity criteria. The parked count is not a throughput result.

The mixed test was configured for 48 hours but ended early. It writes phase reports to `local/v0.1.0-beta.2/endurance/`. Each round uses a fresh database and rotates through 8, 12 and 4 workers across rounds. It combines 10,000 short workflows, 5,000 ordered signals, 600 heartbeating activities, a 40-slot concurrency group, 10,000 timers, a paced overload sweep and a 30-minute load window. Summary counts exclude failing phases but do not imply all offered rates were sustained.

Run `python benchmarks/endurance.py` only after preparing the driver binaries with the baseline launcher and stopping other benchmark suites. Preserve previous reports before rerunning. A low-memory interruption stops the active stack and starts a fresh round after available RAM exceeds 1,800 MiB. A STOP file or low disk ends the run. Test databases are retained. Use the phase logs to identify interrupted rounds, which are excluded from the completed totals.

[Baseline phase results](results/v0.1.0-beta.2/README.md) · [Machine-readable results](results/v0.1.0-beta.2/runs.json) · [Load driver](../test/load/)

## What the baseline measures

This test measures a colocated deployment on Windows with Docker Desktop, Linux amd64, a Ryzen 5 5600H and 16 GB of host RAM. Docker reported 12 logical CPUs and 5.79 GiB RAM. The server, PostgreSQL and clients share that budget. Other applications can influence results. The server and database images are pinned by digest in [the release Compose file](../compose.release.yaml). The beta.2 driver and SDK sources match release commit `5e8477b`. Go 1.27.5 builds the Linux driver and worker with CGO disabled.

One server, one PostgreSQL instance and one driver container run on a private Compose network with no published ports. The [override](night.yml) caps server and database memory at 1,100 and 2,100 MiB. PostgreSQL uses 256 MiB shared buffers and synchronous commit. The driver and all its workers share 1,500 MiB. Each Go client process uses GOMAXPROCS=4. There is no aggregate CPU quota on the benchmark. Saturation can occur well before all cores are busy.

## Planned baseline sequence

1. **Paced load.** Scenario C uses ThreeStep (three activities, four workflow tasks). Offer 10, 20, 30, 40, 50, 65, 80, 100, 130, 160, 200 and 300 workflows/s for 45 seconds each. Stop after two consecutive misses or a drain timeout. The driver may take longer to finish issuing starts when overloaded. It measures completions per second in the second half of the step, including any extension to finish starts. A step passes with no start errors, at least 95% of target starts/s, at least 90% of target completions/s, at most five seconds of target backlog and p99 at most ten seconds. A clean driver exit means the reliability check passed even if a rate was missed.
2. **Bursts.** Run six L1 batches of 2,000 workflows with 2, 4, 8, 8, 4 and 2 workers on one growing database. L1 checks event histories against the state tables. Burst latency includes queueing. Compare equal-sized batches separately from paced tests.
3. **Recovery.** Run L4 on fresh stacks with 4,000 synthetic workflows per trial. L4 kills and replaces individual worker processes. The supervisor also restarts either the benchmark server or PostgreSQL about 18 seconds into a trial with a two-second stop grace period. Only the supervisor injects service restarts. The driver's external-mode server messages are placeholders. The JSON restart time is the offset when Docker returned, not time to full recovery. Failed starts and timeouts need investigation. These tests do not establish exactly-once external side effects.
4. **Open runs.** L9 attempts 10k, 50k and 100k six-hour sleepers on separate databases. Each test compares two 20-second probes at a fixed 100 workflows/s. This exceeds the initial pilot capacity, so inspect both probes and actual open counts before attributing differences to database size. Parked runs are intentionally open. These are not simultaneous active workers. Stop scaling if the observed count falls below 95% of target or the preliminary phases have exceeded 2.5 hours.
5. **Soak.** Twelve 30-minute paced windows on a growing database, starting at 80% of the best pilot target. Workers restart between windows. Increase by one workflow/s toward 95% of the pilot after low-latency windows, decrease by 20% after a rate miss. On incomplete runs, retain the old database, start a fresh stack and cut the rate by 35%. Do not interpret a reset as continuous uptime. Finish with an L1 burst and a fresh capacity sweep.

6. **Pressure tests.** If both sweeps find a passing rate and time permits, run five-minute steps with 4, 8 and 2 workers on separate databases. Start at 90% of the lower passing rate, increase through 100%, 110%, 120%, 140%, 170%, 210% and 260%, and apply the same overload stop criteria. These resolve the capacity boundary more closely than the 45-second pilot.

## Reading results

Latency in seconds is PostgreSQL closed_at minus created_at for completed runs. Phase percentiles pool all rates and include the drain. Compare individual steps in the paced table. L9 phase latency covers closed probes only. DB size is cumulative per stack. WAL is generated volume per phase, including initialization for the pilot, not retained filesystem size. Docker CPU and memory are sampled approximately every 30 seconds. Peaks between samples may be missed. Per-step CPU fields in the Go JSON are empty because the driver has no Docker socket. Use the supervisor's resources array instead.

Check exit status, observed counts, start errors, duplicates, history checks and backlog before using any speed figure. The memory plot is sampled container usage including PostgreSQL and does not prove the absence of leaks. Compare future releases on the same machine with identical workload, settings, warm-up and database state. Repeat the sweep several times before claiming a speedup.

## Reproduce

These tests run for hours and can consume significant disk space. Use a disposable environment. The optional pressure sweep requires a completed baseline.

On a clean Windows checkout with Python 3.13, PowerShell, Docker Desktop running Linux containers and Compose v2 with !reset support, run `./benchmarks/start.ps1` from the repository root. Use a dedicated test machine or a fresh Windows profile with unused test project names. Keep AC connected. The run requests that Windows avoid idle sleep without changing the permanent power plan. It cannot prevent a manual suspend, reboot or lid-close action.

The supervisor updates the report at phase boundaries. Local artifacts under `$HOME/sutra-night-beta2` include per-phase logs, Docker samples and cumulative SQL execution statistics by query ID. Place an empty file named STOP there for a controlled early stop. The runner stops its active stack at exit and retains test volumes for diagnosis. Do not run two copies simultaneously.

The supervisor checks a ten-hour budget, a 45 GiB host disk reserve, 25 GiB inside Docker, 650 MiB available Windows RAM and 40% remaining battery when unplugged. Checks are periodic. Leave room for Docker's virtual disk to grow.

## Shared-host stress trials

The endurance run that started on December 14 shared the machine with extra load from 09:47:50 IST onward, starting in round 000, phase 6. Exclude overlapping phases from isolated capacity comparisons. Two initial trials with 12 and 16 workers were interrupted after PostgreSQL write contention reduced total completions. A follow-up four-worker trial was also interrupted due to contention. Partial counts are excluded.

After stopping endurance, for a standalone unpaced workload, run `python benchmarks/burst.py 3 <deadline-unix-seconds>` with the existing test binaries. Each cycle uses a fresh Compose project, synchronous commits and two, four or eight workers. Successful cycles retain the reports and remove their disposable database. Interrupted cycles keep their database. A STOP file inside the individual burst output directory stops just that workload. Rates from different scenarios or time windows cannot be added to estimate single-server throughput.

## Adaptive capacity run

Run `python benchmarks/burst.py 12 <deadline-unix-seconds>` after the previous supervisor exits. This profile keeps the same phase order and four worker processes, allows all 12 logical CPUs across all containers, and sets the driver and worker Go memory targets to 256 MiB each. PostgreSQL uses 768 MiB of shared buffers and 32 MiB of WAL buffers. Both fsync and synchronous commit must be on.

The first four cycles compare 32, 20, 12 and 44 server database connections. Each cycle runs two 10,000-timer batches, 5,000 three-activity workflows and 200 signal workflows, for 25,200 total. After calibration, selection uses the mean of the last three successful cycle durations for each setting, including setup and teardown. Every eighth cycle rotates through the settings again. Interrupted or failed cycles do not contribute to selection. Compare like scenarios separately. This profile changes several parameters together and measures throughput under load, not a guaranteed sustainable rate.

On December 14, zero-based cycles 0-40 used 12 logical CPUs. Cycles 42-104 used CPUs 0-9, with driver affinity applied shortly after startup. Cycles 41 and 105 were transitional. Cycle 106 onward uses all 12 logical CPUs.

### Larger batches on 12 logical CPUs

Add `--large` after the deadline in the capacity command to run 50,200 workflows per complete cycle. Each timer phase uses six worker processes and 20,000 timers. The three-activity phase uses four workers and 10,000 workflows. The signal phase still uses four workers and 200 workflows. Results go to a separate large-12 directory with a unique suffix. Larger batches change the timer wake schedule and queue latency. Compare end-to-end cycle rates and check timer lag before claiming a performance improvement.

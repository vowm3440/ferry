# Windows Acceptance Matrix

```yaml
schemaVersion: 1
platform: Windows amd64
report: acceptance-report.json + acceptance-report.md
```

Run the private, automated matrix with `powershell -ExecutionPolicy Bypass -File scripts/acceptance.ps1`. Use `-MatrixOnly` for the fast matrix without building or packaging. Default binary and report directories are unique paths under the system temporary directory. Explicit `-BinDir` and `-OutReportDir` paths must also resolve outside the repository.

An acceptance report contains `schemaVersion`, `generatedAt`, `gitCommit`, `windowsBuild`, `version`, `artifacts` (name, path, SHA-256), `gates` (one result per release gate), and `dimensions`. Every dimension record contains `id`, `dimension`, `title`, `mode` (`automated`, `readonly-host`, `vm`, or `manual-hardware`), `status` (`PASS`, `FAIL`, `SKIP`, or `NOT_RUN`), `evidence`, and `notes`. Optional checks may be `SKIP`; unexecuted VM or hardware work must remain `NOT_RUN`. Neither status is evidence of a pass.

## Seven Dimensions

| Dimension | Automated evidence | Host / VM / hardware evidence |
| --- | --- | --- |
| Clean Install | NSIS package artifact and SHA-256; private config cold-start/path tests; portable package extraction checks `.portable` without using `%LOCALAPPDATA%\Ferry`. | `vm`: install the candidate setup, launch once with a private config directory, exit, and record the resulting config path and service state. |
| Upgrade | `TestReleaseGateZeroConfigLoss` migrates a v1 fixture and compares nodes, groups, rules, app groups, TUN, DNS, and scenes after reload. | `vm`: install Ferry v1.1.0, upgrade to the candidate, and compare each persisted configuration field before and after. |
| Portable | `.portable` and `data` directory resolution tests; package the portable ZIP, extract it under the private acceptance directory, and verify its marker and binaries. | Launch/exit the extracted package in an isolated VM and verify it never reads or writes `%LOCALAPPDATA%\Ferry`. |
| Service Mode | IPC authentication, lifecycle, stress restart, and clean subprocess shutdown tests use a private `ferry-core.exe`; no Windows service is installed by automation. | `readonly-host`: optional `verify-machine.ps1 -ReadOnlyHostCheck`. `vm`: install, repair, stop, restart, and uninstall FerryCore, recording service and IPC evidence. |
| TUN | Compile tagged core; `TestTunZeroSpuriousRestartOnRouteChatter`, synthetic self-heal tests, `TestReleaseGateTunExitClean`, and deterministic snapshot comparisons. | `readonly-host`: optional service/adapter sample. `vm`: compare snapshots before and after an isolated TUN run using `verify-machine.ps1 -CheckTunExitClean`; the comparison reports residuals and never deletes routes or adapters. |
| Sleep/Wake | Synthetic power-resume event and single-recovery tests, including cooldown and duplicate-restart checks. | `manual-hardware`: record physical laptop S0ix/S3 lid-close and wake behavior, OS power mode, Ferry logs, and whether one recovery occurred. |
| Network Switch | Interface/route debounce, unchanged-fingerprint suppression, and network-scene evaluation tests. | `manual-hardware` or `vm`: record Wi-Fi/wired handoff and DHCP address update with before/after interface and route evidence. |

## Release Gates

All three gates are mandatory and automatic failures block packaging and publishing. Local fixtures use loopback ports, temporary storage, fake registries, and private binaries; none changes host WinINet, service, adapter, or route state.

| Gate | Required automated tests | Isolation and blocking rule |
| --- | --- | --- |
| Gate 1: Zero Config Loss | `TestReleaseGateZeroConfigLoss` | Temporary `state.dat`, simulated interrupted writes, v1 migration fixture, partial-view round trips, and a private `FERRY_CONFIG_DIR`. Any persistence, migration, or field comparison failure blocks release. |
| Gate 2: Proxy Fault Recovery | `TestReleaseGateProxyFaultRecovery`; `TestReleaseGateSysProxyJournalRecovery` | Real sing-box Host with two loopback SOCKS5 servers and a loopback HTTP origin; fake registry and journal only. Failure to establish traffic, fail over, recover, restore owned settings, preserve a foreign proxy, or release ports blocks release. |
| Gate 3: Zero Residual TUN State | `TestReleaseGateTunExitClean`; `TestTunZeroSpuriousRestartOnRouteChatter`; `scripts/tests/tun-exit-clean.ps1` | Non-elevated core lifecycle assertions and offline snapshots are automated. They do not prove OS route cleanup. A residual snapshot is FAIL; the isolated-VM comparison and physical/hardware evidence remain separately identified and cannot be inferred from these tests. |

`TestReleaseGateTunExitClean` checks core state, listener, connection, and subscription teardown without enabling a privileged TUN device. To capture actual OS state, first run in a rollback-capable VM with `FERRY_ISOLATED_VM=1` and `-IsolatedVmConfirmed`, save a baseline before the test-owned TUN session, exit that session, then capture the after snapshot. Capture with `verify-machine.ps1 -CheckTunExitClean -IsolatedVmConfirmed -BaselineJson <baseline.json>` before the run, then `verify-machine.ps1 -CheckTunExitClean -IsolatedVmConfirmed -TestOwnedRuntime -BaselineJson <baseline.json> -AfterJson <after.json>` after exit. If both JSON paths already exist, comparison is offline and needs no VM confirmation. Snapshot capture is read-only with respect to Windows networking; comparison never cleans up residuals.

## Release Decision

- Any `FAIL` in a release gate or automated dimension blocks packaging/publishing and must be fixed before rerun.
- `SKIP` is allowed only for explicitly optional checks, such as read-only host observation or a build skipped by `-MatrixOnly`.
- Required VM and manual-hardware checks remain `NOT_RUN` until their evidence is attached. They must not be represented by automated simulation results.
- Release workflow artifacts must include the acceptance JSON/Markdown report alongside package artifacts. Stable promotion requires review of every required VM and hardware record, not merely green CI.

## Safe Commands

```powershell
powershell -ExecutionPolicy Bypass -File scripts/acceptance.ps1 -MatrixOnly
powershell -ExecutionPolicy Bypass -File scripts/acceptance.ps1 -Version 1.2.0
powershell -ExecutionPolicy Bypass -File scripts/verify-machine.ps1 -CheckTunExitClean -BaselineJson <baseline.json> -AfterJson <after.json>
```

The first two commands create reports and artifacts only in private temporary directories by default. The snapshot comparison command is offline when both JSON files already exist. Never run an active TUN start/stop experiment on the development host.

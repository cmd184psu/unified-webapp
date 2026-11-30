# Unconfined verification

Agentflow can run an owner-registered host verification command for one task. The four eligible models are Sonnet, Terra, Muse and Grok. Agentflow requires an exact registered backend and model pair, a successful worker stage on the same attempt and queue, and an owner-enabled backend. The normal worker, reviewer, and feedback command paths use their existing execution policies.

## Configure a profile

The server's Agentflow config accepts `unconfined_verification_owner`, the exact LDAP or passkey subject of the operator, and `unconfined_verification_profiles`, a list of task profiles. A profile contains `name`, `project`, numeric `effort`, `task`, absolute `executable` and `directory` paths, the executable's lowercase hex `sha256`, literal `args`, `code_provenance`, and `timeout_seconds` from 1 to 300. Agentflow accepts one profile per task.

Use an owner-reviewed executable and trusted inputs outside Agentflow's task directories. Agentflow copies the approved executable to a fresh directory, validates the copied bytes against the digest, and runs the copy with a minimal environment. Use a command that works from that copy and the configured working directory. Use separate profiles and an isolated fixture output for tests whose host command needs local game tooling.

For an effort with a named host verification profile, configure C# and Godot checks through that profile. Agentflow rejects direct .NET, MSBuild, and Godot commands in that effort's ordinary project feedback before creating its baseline or running sandbox feedback. Keep project feedback limited to checks that work in the sandbox.

Set `task_inputs` to an explicit list of worktree-relative data files the executable should verify. Agentflow copies only those regular files from the current attempt into a fresh directory and passes its path in `AF_VERIFICATION_INPUT_DIR`. The list accepts up to 128 files and 16 MiB in total. Paths through links, Git metadata and paths outside the attempt are refused. The executable must treat these files as input data. Each completed command audit records the staged inputs' SHA-256, attempt ID, and queue hash.

For an oracle refresh, set `json_output` to the approved absolute destination and leave `args` empty. Use a pinned, trusted producer that writes only to the temporary path supplied through `AF_VERIFICATION_OUTPUT` and checks the game's expected turn and required fields before exit. The service's filesystem permissions apply to the producer. Agentflow validates the JSON and publishes it atomically after the structural, host, ordinary feedback, and queue checks pass. The result limit is 16 MiB. A failed, canceled, or stale verification leaves the previous file in place. Agentflow preserves an existing fixture's permission bits and creates new fixtures with mode `0600`.

An authenticated owner can `PUT /api/backends/{name}/unconfined-verification` with `{"enabled":true}` or `{"enabled":false}`. Use the configured LDAP or passkey owner identity, or a bearer API key whose name matches that identity and whose sole scope is `agentflow:host-grant`. This scope authorizes only the grant endpoint. An unconfigured installation starts with every backend disabled for host verification. Retirement or a change to the backend's executable identity revokes the grant.

## Verify and audit

When a configured task reaches verification, Agentflow checks the recorded worker identity and current backend permission. Ineligible tasks wait and appear in Attention. Agentflow records the approved task, profile, worker, and backend before starting the executable, then records the outcome. Attention shows recent host verification activity. The checks and audit use profile names and outcome categories.

For a C# oracle pilot, install an approved producer for the isolated save snapshot, verify that producer with the expected fixture, and compare the produced JSON before registering its profile. Review the path and provenance of every argument passed to the producer.

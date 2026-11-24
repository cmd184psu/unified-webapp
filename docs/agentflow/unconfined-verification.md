# Unconfined verification

Agentflow can run an owner-registered host verification command for one task. The four eligible models are Sonnet, Terra, Muse and Grok. Agentflow requires an exact registered backend and model pair, a successful worker stage on the same attempt and queue, and an owner-enabled backend. The normal worker, reviewer, and feedback command paths use their existing execution policies.

## Configure a profile

The server's Agentflow config accepts `unconfined_verification_owner`, the exact LDAP or passkey subject of the operator, and `unconfined_verification_profiles`, a list of task profiles. A profile contains `name`, `project`, numeric `effort`, `task`, absolute `executable` and `directory` paths, the executable's lowercase hex `sha256`, literal `args`, `code_provenance`, and `timeout_seconds` from 1 to 300. Agentflow accepts one profile per task.

Use an owner-reviewed executable and trusted inputs outside Agentflow's task directories. Agentflow copies the approved executable to a fresh directory, validates the copied bytes against the digest, and runs the copy with a minimal environment. Use a command that works from that copy and the configured working directory. Use separate profiles and an isolated fixture output for tests whose host command needs local game tooling.

For an oracle refresh, set `json_output` to the approved absolute destination and have the producer write only to the path supplied through `AF_VERIFICATION_OUTPUT`. The producer checks the game's expected turn and required fields before exit. Agentflow checks the produced file is well-formed JSON and publishes it atomically after success. The result limit is 16 MiB.

An authenticated owner can `PUT /api/backends/{name}/unconfined-verification` with `{"enabled":true}` or `{"enabled":false}`. The owner identity is checked independently of the API key and ordinary backend edit routes. An unconfigured installation starts with every backend disabled for host verification. Retirement or a change to the backend's executable identity revokes the grant.

## Verify and audit

When a configured task reaches verification, Agentflow checks the recorded worker identity and current backend permission. Ineligible tasks wait and appear in Attention. Agentflow records the approved task, profile, worker, and backend before starting the executable, then records the outcome. Attention shows recent host verification activity. The checks and audit use profile names and outcome categories.

For a C# oracle pilot, install an approved producer for the isolated save snapshot, verify that producer with the expected fixture, and compare the produced JSON before registering its profile. Review the path and provenance of every argument passed to the producer.

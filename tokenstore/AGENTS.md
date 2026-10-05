# `staging/httpdispatcher/tokenstore` delta

Inherits the module rules from `staging/httpdispatcher/AGENTS.md` (no hotel
imports, host functions installed unwrapped); this file covers only the token
store (memory / redis / failover) kernel.

- `memory.go`, `redis.go`, and `failover.go` are the supported backends; new
  stores land here before being used.
- `redis.go` takes a four-method `Client`, `failover.go` logs through `Logger`
  (`logging.go`). Adding a call to either means the host's client or logger must
  already provide it; hotel installs them from `common/httpdispatcher/hotel_infra.go`.
- `errors.go` defines the typed token-store error contract;
  callers translate, not swallow.
- Token lifetime and rotation are config-driven; hard-coded TTLs
  in business code are a review blocker.

## Proving commands

- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher test ./tokenstore/... -count=1`
- `python3 build/scripts/verify/go_slot.py -- go -C staging/httpdispatcher test ./tokenstore/... -run Failover -count=1`

## Code Review Rules

- Flag ad-hoc token caching in business code, hard-coded TTLs,
  and silent error-type renames.

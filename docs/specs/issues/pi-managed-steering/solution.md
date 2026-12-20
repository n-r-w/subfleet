# ISS.20: Managed Pi chats cannot steer an active reply

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Implemented managed Pi steering with delivery correlation for both text and images through the managed RPC stream (`internal/infra/driver/pi/submission/managed_steer.go`, `correlated_steer.go`, `managed_session.go`).

## Constraints and alternatives

Bind the request to the selected attempt and capability revision. Distinguish insertion into Pi’s native queue from actual consumption. A running tool may finish before Pi reads the correction. If the turn ends first, preserve the draft or show the known disposition; never submit it again automatically.

## Verification

Verified with managed Pi driver unit tests, `cmd/subfleet/managed_pi_integration_test.go`, and the fake Pi peer fixture (`cmd/subfleet/testdata/managed_pi.mjs`).

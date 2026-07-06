## ADDED Requirements

### Requirement: Staleness alerts from the store
An evaluator goroutine SHALL check heartbeat staleness on a fixed cadence (30s) by querying the `heartbeats` table: strategy heartbeats and datasource heartbeats each against their configured thresholds. Evaluating against the store (not the in-memory registry) is required, so a firing alert also proves the persistence path is working.

#### Scenario: Stalled strategy alert
- **WHEN** a strategy's `last_seen` exceeds its staleness threshold
- **THEN** a Slack message is posted identifying the strategy, its client_id, and the heartbeat age

#### Scenario: Persistence failure surfaces as staleness
- **WHEN** the flush path is broken but strategies are still running
- **THEN** heartbeat rows go stale and staleness alerts fire — the pipeline failure is visible, not silent

### Requirement: Error-rate alert
A logrus hook SHALL increment an error counter for error-level log entries, and the evaluator SHALL alert when the windowed error rate breaches its threshold. Full log capture is explicitly out of scope.

#### Scenario: Error burst
- **WHEN** the error count in the configured window exceeds the threshold
- **THEN** a Slack alert is posted with the count and window; log contents are not stored or forwarded

### Requirement: Alert de-duplication and recovery
Each rule SHALL fire once on breach, re-notify at most hourly while the condition persists, and post a recovery notice when the condition clears.

#### Scenario: Persistent breach does not spam
- **WHEN** a strategy stays stalled for three hours
- **THEN** at most four Slack messages result (initial + hourly re-notifies), followed by one recovery message when heartbeats resume

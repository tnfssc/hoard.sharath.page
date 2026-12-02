-- Platform default per-request CPU went 10 ms -> 50 ms (decision 2026-12-02,
-- .agents/notes/platform/decision-cpu-50ms.md). New orgs need no change: their
-- cpu_ms_per_request is NULL and follows the built-in default. Rows holding the
-- old default are moved. That also moves an admin override that was set to 10
-- on purpose, since the two can't be told apart; admins can set 10 again.
UPDATE org_quotas SET cpu_ms_per_request = 50 WHERE cpu_ms_per_request = 10;

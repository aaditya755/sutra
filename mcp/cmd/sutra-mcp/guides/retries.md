# Activity retries

Keep workflow code deterministic. Use sutra.Sleep for durable delays. Put network calls and database writes inside activities. Use a stable idempotency key for external effects because a worker can lose its lease after a write. The workflow example sets StartToClose to ten seconds per attempt and MaxAttempts to three including the initial attempt.

A RETRY_WAIT activity has a delayed next attempt. Check next_attempt_at and queue_paused before changing workers. A max_attempts value of zero means unlimited attempts. Inspect failure messages privately in the console. Never paste credentials or customer data into a prompt.

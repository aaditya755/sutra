# Diagnose stalled work

With a reader key, use sutra_list_workflows filtered by BLOCKED, then sutra_inspect_workflow with both IDs. BLOCKED means workflow code diverged from recorded history. Compare the deployed version to the last compatible version and replay a sanitized history offline before retrying.

For RUNNING workflows check blockers for a timer or outstanding activity. Use sutra_get_queues to compare oldest_ready_seconds with workflow_ready and activity_ready. If a queue is paused, adding workers will not drain it. For retries use sutra_list_pending_activities with state RETRY_WAIT. A FAILED run is closed. Inspect sensitive error details directly in the console.

Viewer keys can only use sutra_get_counts for aggregates over the latest 500 matching runs. They cannot inspect individual workflows. Offline mode has guides only.

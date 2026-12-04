-- Existing JSON-only archives are left readable without an automatic backfill.
ALTER TABLE archived_runs ADD COLUMN parquet_object text,
    ADD COLUMN parquet_pending boolean NOT NULL DEFAULT false;
CREATE INDEX archived_runs_parquet_pending ON archived_runs (run_id) WHERE parquet_pending;

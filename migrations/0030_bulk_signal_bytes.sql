-- Bulk signals are delivered later, when only the stored payload may be available.
-- Keep the original JSON length. Existing operations and older writers leave it unknown.
-- Existing rows are NULL by construction. Avoid scanning them under the table lock.
ALTER TABLE bulk_operations
    ADD COLUMN signal_bytes bigint,
    ADD CONSTRAINT bulk_signal_bytes_nonnegative CHECK (signal_bytes >= 0) NOT VALID;

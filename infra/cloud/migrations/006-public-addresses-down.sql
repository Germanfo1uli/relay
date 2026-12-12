BEGIN;
SELECT pg_advisory_xact_lock(50270301);
SELECT pg_advisory_xact_lock(50270302);
LOCK TABLE relay_public_addresses IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM relay_public_addresses) THEN
        RAISE EXCEPTION 'Address reservations exist. Keep the table during binary rollback.';
    END IF;
END $$;
DROP TABLE relay_public_addresses;
COMMIT;

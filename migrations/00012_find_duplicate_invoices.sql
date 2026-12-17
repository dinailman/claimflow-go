-- +goose Up
-- Carriers do not repeat an invoice number with the same case and spacing every time.
-- The column is the one definition of "the same number"; invoice_number stays as sent.
ALTER TABLE cases ADD COLUMN normalized_invoice_number text NOT NULL
    GENERATED ALWAYS AS (lower(btrim(invoice_number, E' \t\r\n'))) STORED;

DROP INDEX cases_carrier_invoice, cases_booking;
-- seq comes last so that the first earlier case is the first index entry.
CREATE INDEX cases_carrier_invoice ON cases (carrier_id, normalized_invoice_number, seq);
CREATE INDEX cases_booking ON cases (booking_id, seq);

-- +goose Down
DROP INDEX cases_carrier_invoice, cases_booking;
ALTER TABLE cases DROP COLUMN normalized_invoice_number;
CREATE INDEX cases_carrier_invoice ON cases (carrier_id, invoice_number);
CREATE INDEX cases_booking ON cases (booking_id);

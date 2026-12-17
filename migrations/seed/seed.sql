-- Synthetic data. The carriers and shipments are invented.
INSERT INTO carriers (code, name) VALUES
    ('NORTHLINE', 'Northline Freight'),
    ('BLUEHARBOR', 'Blue Harbor Logistics'),
    ('SUMMIT', 'Summit Road Haulage')
ON CONFLICT (code) DO NOTHING;

INSERT INTO bookings (reference, carrier_id, origin, destination, agreed_rate_cents, promised_delivery_on, delivered_on)
SELECT b.reference, c.id, b.origin, b.destination, b.rate, b.promised, b.delivered
FROM (VALUES
    ('BK-1001', 'NORTHLINE',  'Chicago, IL', 'Columbus, OH',   125000, DATE '2026-11-10', DATE '2026-11-10'),
    ('BK-1002', 'NORTHLINE',  'Dallas, TX',  'Memphis, TN',     98000, DATE '2026-11-12', DATE '2026-11-15'),
    ('BK-1003', 'BLUEHARBOR', 'Newark, NJ',  'Pittsburgh, PA', 143500, DATE '2026-11-14', DATE '2026-11-13'),
    ('BK-1004', 'BLUEHARBOR', 'Savannah, GA','Nashville, TN',  112000, DATE '2026-11-18', NULL),
    ('BK-1005', 'SUMMIT',     'Denver, CO',  'Omaha, NE',       87500, DATE '2026-11-20', DATE '2026-11-20'),
    ('BK-1006', 'SUMMIT',     'Reno, NV',    'Boise, ID',       76000, DATE '2026-11-21', DATE '2026-11-21')
) AS b (reference, carrier, origin, destination, rate, promised, delivered)
JOIN carriers c ON c.code = b.carrier
ON CONFLICT (reference) DO NOTHING;

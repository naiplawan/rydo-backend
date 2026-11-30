ALTER TABLE vehicles
    ADD COLUMN km_per_liter_is_estimate boolean,
    ADD COLUMN fuel_price_is_estimate boolean,
    ADD COLUMN reserve_is_estimate boolean;

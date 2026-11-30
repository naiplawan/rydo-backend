ALTER TABLE vehicles
    ADD COLUMN installment_or_rent_per_month NUMERIC(12,2)
        CHECK (installment_or_rent_per_month >= 0 AND installment_or_rent_per_month <> 'NaN'::numeric),
    ADD COLUMN insurance_per_year NUMERIC(12,2)
        CHECK (insurance_per_year >= 0 AND insurance_per_year <> 'NaN'::numeric),
    ADD COLUMN tax_per_year NUMERIC(12,2)
        CHECK (tax_per_year >= 0 AND tax_per_year <> 'NaN'::numeric),
    ADD COLUMN compulsory_insurance_per_year NUMERIC(12,2)
        CHECK (compulsory_insurance_per_year >= 0 AND compulsory_insurance_per_year <> 'NaN'::numeric),
    ADD COLUMN accessory_cost NUMERIC(12,2)
        CHECK (accessory_cost >= 0 AND accessory_cost <> 'NaN'::numeric),
    ADD COLUMN accessory_useful_months INTEGER
        CHECK (accessory_useful_months > 0);

ALTER TABLE users
    ADD COLUMN emergency_reserve_per_workday NUMERIC(12,2)
        CHECK (emergency_reserve_per_workday >= 0 AND emergency_reserve_per_workday <> 'NaN'::numeric);

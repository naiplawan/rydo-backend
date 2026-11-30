ALTER TABLE users DROP COLUMN emergency_reserve_per_workday;

ALTER TABLE vehicles
    DROP COLUMN installment_or_rent_per_month,
    DROP COLUMN insurance_per_year,
    DROP COLUMN tax_per_year,
    DROP COLUMN compulsory_insurance_per_year,
    DROP COLUMN accessory_cost,
    DROP COLUMN accessory_useful_months;

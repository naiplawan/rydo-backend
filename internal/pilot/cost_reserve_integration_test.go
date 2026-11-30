package pilot

import (
	"os"
	"testing"
)

func TestCostReserveStorage(t *testing.T) {
	f := setup(t)
	a, _ := f.login("line-A")
	b, _ := f.login("line-B")
	first, second := f.vehicle(a), f.vehicle(b)
	ctx := t.Context()

	execSQL := func(sql string, args ...any) {
		t.Helper()
		if _, err := testDB.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	assertCosts := func(vehicle, expected string) {
		t.Helper()
		var got string
		err := testDB.QueryRow(ctx, `SELECT concat_ws('|',
			coalesce(v.installment_or_rent_per_month::text, 'null'),
			coalesce(v.insurance_per_year::text, 'null'),
			coalesce(v.tax_per_year::text, 'null'),
			coalesce(v.compulsory_insurance_per_year::text, 'null'),
			coalesce(v.accessory_cost::text, 'null'),
			coalesce(v.accessory_useful_months::text, 'null'),
			coalesce(u.emergency_reserve_per_workday::text, 'null'),
			v.maintenance_reserve_per_km)
			FROM vehicles v JOIN users u ON u.id=v.user_id WHERE v.id=$1`, vehicle).Scan(&got)
		if err != nil || got != expected {
			t.Fatalf("stored costs = %q, want %q, err = %v", got, expected, err)
		}
	}
	const empty = "null|null|null|null|null|null|null|0.600"
	assertCosts(first, empty)
	execSQL(`UPDATE vehicles SET installment_or_rent_per_month=2500.01, insurance_per_year=1200.34,
		tax_per_year=300, compulsory_insurance_per_year=360, accessory_cost=9999999999.99,
		accessory_useful_months=1200 WHERE id=$1`, first)
	execSQL(`UPDATE users SET emergency_reserve_per_workday=0 WHERE id=(SELECT user_id FROM vehicles WHERE id=$1)`, first)

	want(t, f.request("PATCH", "/api/v1/vehicles/"+first, a, map[string]any{"name": "Renamed"}, nil), 200)
	profile := map[string]any{"display_name": "Rider A", "timezone": "Asia/Bangkok", "preferred_platform_codes": []string{"grab"}}
	want(t, f.request("PUT", "/api/v1/me/profile", a, profile, nil), 200)
	want(t, f.request("GET", "/api/v1/me/profile", b, nil, nil), 200)
	assertCosts(first, "2500.01|1200.34|300.00|360.00|9999999999.99|1200|0.00|0.600")
	assertCosts(second, empty)

	execSQL(`UPDATE users SET emergency_reserve_per_workday=50.01 WHERE id=(SELECT user_id FROM vehicles WHERE id=$1)`, first)
	execSQL(`UPDATE vehicles SET insurance_per_year=0 WHERE id=$1`, first)
	assertCosts(first, "2500.01|0.00|300.00|360.00|9999999999.99|1200|50.01|0.600")
	execSQL(`UPDATE vehicles SET insurance_per_year=NULL WHERE id=$1`, first)
	const updated = "2500.01|null|300.00|360.00|9999999999.99|1200|50.01|0.600"
	assertCosts(first, updated)
	for _, statement := range []string{
		`UPDATE vehicles SET tax_per_year=12, installment_or_rent_per_month='NaN' WHERE id=$1`,
		`UPDATE vehicles SET tax_per_year=12, insurance_per_year=-0.01 WHERE id=$1`,
		`UPDATE vehicles SET tax_per_year=12, accessory_useful_months=0 WHERE id=$1`,
		`UPDATE users SET emergency_reserve_per_workday='NaN', display_name='Invalid' WHERE id=(SELECT user_id FROM vehicles WHERE id=$1)`,
	} {
		if _, err := testDB.Exec(ctx, statement, first); !pgCode(err, "23514") {
			t.Fatalf("expected check violation for invalid update, got %v", err)
		}
		assertCosts(first, updated)
	}
	if r := want(t, f.request("GET", "/api/v1/me/profile", a, nil, nil), 200); data(r)["display_name"] != "Rider A" {
		t.Fatalf("invalid reserve update modified display name: %v", r.body)
	}
	execSQL(`UPDATE users SET emergency_reserve_per_workday=NULL WHERE id=(SELECT user_id FROM vehicles WHERE id=$1)`, first)
	assertCosts(first, "2500.01|null|300.00|360.00|9999999999.99|1200|null|0.600")
	assertCosts(second, empty)
}

func TestCostReserveMigrationPreservesLegacyRows(t *testing.T) {
	ctx := t.Context()
	tx, err := testDB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	execSQL := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	migrate := func(direction string) {
		t.Helper()
		sql, err := os.ReadFile("../../db/migrations/000006_cost_reserve_inputs." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		execSQL(string(sql))
	}
	migrate("down")
	execSQL(`WITH rider AS (INSERT INTO users(line_user_id, display_name) VALUES ('legacy-cost-rider', 'Original') RETURNING id)
		INSERT INTO vehicles(user_id,name,km_per_liter,fuel_price_per_liter,maintenance_reserve_per_km)
		SELECT id,'Legacy vehicle',40,35,0.6 FROM rider`)
	assertLegacyRow := func() {
		t.Helper()
		var got string
		err := tx.QueryRow(ctx, `SELECT concat_ws('|', u.display_name, v.name, v.km_per_liter, v.fuel_price_per_liter,
		v.maintenance_reserve_per_km,
		num_nonnulls(v.installment_or_rent_per_month, v.insurance_per_year, v.tax_per_year,
			v.compulsory_insurance_per_year, v.accessory_cost, v.accessory_useful_months, u.emergency_reserve_per_workday))
		FROM users u JOIN vehicles v ON u.id=v.user_id WHERE u.line_user_id='legacy-cost-rider'`).Scan(&got)
		if err != nil || got != "Original|Legacy vehicle|40.000|35.00|0.600|0" {
			t.Fatalf("legacy values after migration = %q, err = %v", got, err)
		}
	}
	migrate("up")
	assertLegacyRow()
	execSQL(`UPDATE vehicles SET accessory_cost=10.99 WHERE name='Legacy vehicle'`)
	migrate("down")
	migrate("up")
	assertLegacyRow()
}

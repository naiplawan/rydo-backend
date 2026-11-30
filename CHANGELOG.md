# Changelog

## Unreleased

Initial pilot snapshot. The runtime OpenAPI document identifies this API as `0.2.0-local-pilot`.

### Added

- LINE sign-in, session refresh and logout, rider profiles, delivery platforms, and vehicle settings.
- Vehicle cost estimates now record provenance for fuel efficiency, fuel price, and the maintenance reserve. Older records retain unknown provenance, and vehicle edits preserve saved workday cost snapshots.
- Workday profit previews, confirmed and idempotent saves, edits, history, and daily reports.
- PostgreSQL migrations for the pilot data model, same-rider vehicle ownership, and finite financial values.
- Migration 6 adds nullable storage for vehicle fixed-cost inputs and a separate rider emergency reserve. Existing rows need no backfill, and the API and reports retain their current behavior. Rolling back migration 6 discards any values stored in the new columns.
- Optional LINE webhook ingestion with signature verification, a durable PostgreSQL inbox, and an Asynq worker backed by Redis.
- LINE command replies that link riders to the Today, Record, and Report pages in LIFF.
- Liveness and schema readiness endpoints, plus Swagger UI for the implemented API.
- A Railway container, pre-deploy database migrations, and GitHub Actions verification and deployment from `main`.

### Documentation

- Document the public LINE webhook URL, the frontend API proxy, and the API and worker configuration for LINE messaging.

### Fixed

- Refresh the T01 validation baseline for the implemented pilot API and vehicle cost provenance migration. Check that runtime Swagger covers every T01 path and method together with both health endpoints.
- Verify readiness at and below the minimum supported schema in the local foundation test so later additive migrations can be applied and rolled back independently.

Before first use, configure the database, the LIFF frontend origin and LINE Login channel, and separate signing keys. See [deployment setup](DEPLOYMENT.md). The verification suite uses temporary PostgreSQL and a test double at the LINE verification boundary.

Apply PostgreSQL migrations through version 5 before starting the API. The worker requires version 4 or later. To enable LINE chat replies, configure the webhook, LIFF URL, and worker Redis connection as described in the [local MVP setup](README.md#local-line-mvp-t09-t14t17).

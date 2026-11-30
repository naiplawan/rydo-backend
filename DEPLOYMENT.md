# Railway pilot deployment

Deploy this directory as the root of the GitHub repository. The workflow assumes `main` is the default branch. It verifies pull requests into `main`, and deploys successful `main` pushes or manual runs selected on `main`.

## Railway service

1. In one Railway environment, provision PostgreSQL and an empty API service. Keep PostgreSQL on the private network. Use the API service as the GitHub Actions upload target. If the service already has a GitHub source, disable Railway autodeploys so GitHub Actions is the deploy trigger.
2. In the API service variables, set the values below. Use the exact HTTPS origin of the LIFF frontend, including any nondefault port and omitting the trailing slash. The frontend server can reach the API through Railway's private network when available, or use the public API origin `https://api-production-e29706bd.up.railway.app`. LINE requires public HTTPS ingress for its webhook.

   | Variable | Value |
   |---|---|
   | `DATABASE_URL` | Reference the database service, for example `${{Postgres.DATABASE_URL}}`. |
   | `WEB_APP_URL` | Exact LIFF web origin. The Railway frontend origin is `https://rydo-frontend-production.up.railway.app`. |
   | `LINE_LOGIN_CHANNEL_ID` | Public identifier of the LINE Login channel. The RYDO channel ID is `2012736924`. |
   | `JWT_SIGNING_KEY` | A random secret of at least 32 bytes. |
   | `PREVIEW_SIGNING_KEY` | A separate random secret of at least 32 bytes. |

   Generate each signing key separately with `openssl rand -hex 32`. Set these values in Railway. The API listens on Railway's injected `PORT`.
3. In **Settings → Deploy**, set the **Pre-Deploy Command** to `/app/railway-migrate` and the **Healthcheck Path** to `/health/ready`. The root Dockerfile is detected automatically. Leave the start command at the Dockerfile default. The migration command uses the private database and runs upward only. If it fails, Railway stops the rollout before sending traffic to the new instance.
4. Configure `RYDO_API_UPSTREAM` on the frontend service to the reachable Go origin without a path. Next.js forwards allowlisted `/api/v1/*` app requests, including `Origin` and `Authorization` when present. On auth routes it forwards the RYDO refresh cookie and preserves the corresponding `Set-Cookie`.

[Railway PostgreSQL](https://docs.railway.com/databases/postgresql) · [Pre-deploy commands](https://docs.railway.com/deployments/pre-deploy-command) · [Railway healthchecks](https://docs.railway.com/deployments/healthchecks)

## LINE webhook and worker

Enable `LINE_WEBHOOK_ENABLED` on the Go API only when ready to configure LINE. Both the enabled API and the worker validate `LINE_CHANNEL_SECRET`, `LINE_CHANNEL_ACCESS_TOKEN` and `LIFF_URL`. Use the Messaging API channel's credentials and the LIFF share URL in the form `https://liff.line.me/<LIFF-ID>`, with no trailing slash, query or fragment. Run the worker as a separate service with `/app/rydo-worker`, the shared `DATABASE_URL` and a `REDIS_URL` for Asynq. Keep credentials in service variables.

The Go router registers `POST /webhooks/line` at the API root. Locally, a signed POST returned 200 there with Go and PostgreSQL, and the prefixed path `/api/v1/webhooks/line` returned 404. The checked-in Dockerfiles and frontend Railway config establish the runtime services. The frontend route handler only forwards allowlisted app API requests. The candidate public URL for Messaging API is `https://api-production-e29706bd.up.railway.app/webhooks/line`. Confirm the Railway domain targets the API service and use LINE Console **Verify** to confirm delivery before enabling **Use webhook**.

OA and LIFF configuration, the real webhook response, LINE journeys on iOS and Android, and Thai Privacy Notice approval remain release checks. See the [LINE setup checklist](../rydo-doc/07_LINE_SETUP.md).

## GitHub Actions

Create a GitHub environment named `railway-pilot` and allow deployments from `main`. Add these settings under that environment.

| Type | Name | Value |
|---|---|---|
| Secret | `RAILWAY_TOKEN` | Railway project token scoped to the target environment |
| Variable | `RAILWAY_PROJECT_ID` | Railway project ID |
| Variable | `RAILWAY_ENVIRONMENT_ID` | Railway environment ID |
| Variable | `RAILWAY_SERVICE_ID` | API service ID |

The verification job runs static analysis, race-enabled tests, migration and readiness checks against temporary PostgreSQL, HTTP contract validation, and a container build and smoke check. The deploy job checks out the same revision, uploads it to Railway and waits for the attached deployment to finish. GitHub serializes deployments to this environment.

For a first rollout, check Railway's migration and deploy logs. If the API has an HTTPS domain, verify `GET /health/ready` returns 200 and that `/swagger/index.html` loads. On a failed migration, inspect the database version and failure before retrying. Rolling back an application deployment does not roll back the database schema.

[GitHub deployment environments](https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/manage-environments) · [Railway CLI deployment](https://docs.railway.com/cli/up)

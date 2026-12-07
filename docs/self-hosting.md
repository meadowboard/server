# Self-hosting

A self-hosted Meadowboard is one server binary, with the web client built in, and PostgreSQL 16 or newer. `deploy/compose.yaml` runs both with Docker Compose, for an install with one workspace.

## What you need

- Docker with Compose v2.
- A host name and a reverse proxy that terminates TLS in front of the server (for example Caddy, nginx or Traefik). Passkeys and the session cookie need `https`.
- A way for people to sign in: a mail server for email codes (`MB_SMTP_URL`, STARTTLS or TLS), an OIDC provider (`MB_OIDC_PROVIDERS`), or both. Without either, the owner can still sign in with a code printed on the command line (below) and add a passkey.

## Start

```sh
git clone https://github.com/meadowboard/server.git && cd server
cp deploy/.env.example deploy/.env
# Fill in deploy/.env: the database password, MB_PUBLIC_URL, MB_OWNER_EMAIL and a way to sign in.
docker compose -f deploy/compose.yaml build
docker run --rm meadowboard:local secret-key   # put the output in MB_SECRET_KEY
docker compose -f deploy/compose.yaml up -d
```

On the first start PostgreSQL creates two databases: `meadowboard_control` (accounts and routing) and `meadowboard_workspace` (the workspace's data). The `setup` service then migrates both and runs `meadowboard workspace create --if-missing`, which creates the workspace and makes `MB_OWNER_EMAIL` its owner. It runs on every start and changes nothing once both exist. The server starts when `setup` has finished.

Point your reverse proxy at `127.0.0.1:8080` (`MB_BIND` and `MB_PORT` change that), open `MB_PUBLIC_URL` and sign in as the owner. Invite everyone else from the workspace's members settings.

Without a mail server, ask for a code on the sign-in page as usual (no email is sent), then print one:

```sh
docker compose -f deploy/compose.yaml run --rm setup sign-in-code --workspace default --email you@example.com
```

Enter the printed code on the sign-in page within 10 minutes. Use your `MB_WORKSPACE_SLUG` instead of `default` if you set one. Once you are in, add a passkey in your account settings, so you don't need a code next time.

If the reverse proxy reaches the server through a Docker network rather than the host, set `MB_TRUSTED_PROXIES` to that network's range, so rate limits see people's own addresses.

## Apps on your own network

The server only talks to apps at public addresses. To install an app that runs next to it, for example as another service in the same Compose project, list its host name in `MB_TRUSTED_APP_HOSTS` (comma-separated). The app must still be reached over `https`, with a certificate the server trusts.

## Upgrade

```sh
git pull
docker compose -f deploy/compose.yaml up -d --build
```

`setup` migrates the databases before the new server starts. Migrations only move forward, so back up before upgrading.

## Back up

Back up both databases and keep `deploy/.env`, above all `MB_SECRET_KEY`: without it, stored secrets such as model provider keys can't be read.

```sh
docker compose -f deploy/compose.yaml exec postgres pg_dump -U meadowboard -Fc meadowboard_control > control.dump
docker compose -f deploy/compose.yaml exec postgres pg_dump -U meadowboard -Fc meadowboard_workspace > workspace.dump
```

## Settings

Every setting is an environment variable, listed in [`specs/operations.md`](../specs/operations.md). `deploy/compose.yaml` passes the common ones from `deploy/.env`; add others to the `x-meadowboard-env` block.

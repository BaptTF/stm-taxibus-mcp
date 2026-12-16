# stm-taxibus-mcp

MCP server in Go for automating [STM Taxibus](https://taxicollectif.stm.info) reservations.

## Features

- **Automatic morning / evening direction**: when `direction` is `"auto"` (default), departures before `STM_MORNING_CUTOFF` (default `12:00`) use the morning route and departures at or after the cutoff use the reverse evening route.
- **Change booking time safely**: `reschedule_taxi` verifies availability and books the replacement slot before cancelling the original reservation.
- **Auto-login & session refresh**: authenticates with email/password and re-authenticates automatically if the ASP.NET session expires.
- **Dual transport**: Streamable HTTP on `/mcp` (plus `/healthz`) when `PORT` or `--http` is set, or `stdio` locally.

## Tools

| Tool | Description |
|---|---|
| `list_available_slots` | List bookable departure times for today/tomorrow/YYYY-MM-DD (or all 7 days). |
| `book_taxi` | Book a one-way or same-day round-trip Taxibus reservation (`time`, optional `date`, `direction`, `return_time`, `send_email`). |
| `list_reservations` | List reservations filtered by `upcoming` (default), `all`, `completed`, or `cancelled`. |
| `cancel_reservation` | Cancel an upcoming reservation by its booking ID (`RID`). |
| `reschedule_taxi` | Change the time (and optionally date or direction) of an upcoming reservation safely. |
| `track_taxi` | Check live vehicle tracking status from `Suivre mon véhicule`. |

## Configuration

| Variable | Required | Default | Description |
|---|---|---|---|
| `STM_EMAIL` | yes | — | STM Taxibus login email |
| `STM_PASSWORD` | yes | — | STM Taxibus login password |
| `STM_MORNING_ADP` | yes | — | Morning departure stop number |
| `STM_MORNING_ADS` | yes | — | Morning destination stop number |
| `STM_MORNING_LID` | yes | — | Morning line direction ID |
| `STM_MORNING_LABEL` | no | `#ADP -> #ADS (LID ...)` | Friendly description of the morning route |
| `STM_EVENING_ADP` | yes | — | Evening departure stop number |
| `STM_EVENING_ADS` | yes | — | Evening destination stop number |
| `STM_EVENING_LID` | yes | — | Evening line direction ID |
| `STM_EVENING_LABEL` | no | `#ADP -> #ADS (LID ...)` | Friendly description of the evening route |
| `STM_MORNING_CUTOFF` | no | `12:00` | `HH:MM` cutoff between morning (`<`) and evening (`>=`) in `auto` mode |
| `STM_TIMEZONE` | no | `America/Toronto` | IANA timezone (embedded via `time/tzdata`) |
| `STM_BASE_URL` | no | `https://taxicollectif.stm.info` | Portal base URL |
| `PORT` | no | — | Enables Streamable HTTP on `:<PORT>/mcp` and `/healthz` (omit for stdio) |

## Running locally

```bash
# Streamable HTTP mode
PORT=8080 go run ./cmd/stm-taxibus-mcp

# Stdio mode
go run ./cmd/stm-taxibus-mcp
```

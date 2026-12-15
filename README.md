# eqm

Real-time Japan earthquake & strong motion (kmoni) monitor.  
Live: https://eqm.dododada.me/

## Stack
- **Frontend**: Svelte 5 + MapLibre GL + Vite
- **Backend**: Go (`net/http`, `embed`) — single binary with embedded static assets & data

## Dev
```bash
# Backend
cd backend && go run ./cmd/server

# Frontend
pnpm install
pnpm dev
```

## Build & Deploy
```bash
./scripts/deploy.sh
```

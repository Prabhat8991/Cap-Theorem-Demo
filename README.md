# CAP Theorem Demo (AP vs CP)

This project demonstrates CAP tradeoffs with three replicated Go nodes.

- `AP` mode: nodes accept writes even during partition (availability first, eventual consistency after heal).
- `CP` mode: partitioned nodes reject writes (consistency first, lower availability).
- PostgreSQL stores event history and per-node key snapshots for observability.
- Frontend dashboard controls mode, writes, partitions, and shows node states.

## Project Structure

- `backend/` Go node service
- `frontend/` static dashboard
- `k8s/` Kubernetes manifests
- `scripts/partition-demo.sh` apply/remove pod partition policy

## Local Run (without Kubernetes)

Run 3 nodes:

```bash
cd backend
PORT=8081 NODE_NAME=node-1 PEERS=http://localhost:8081,http://localhost:8082,http://localhost:8083 go run node.go
PORT=8082 NODE_NAME=node-2 PEERS=http://localhost:8081,http://localhost:8082,http://localhost:8083 go run node.go
PORT=8083 NODE_NAME=node-3 PEERS=http://localhost:8081,http://localhost:8082,http://localhost:8083 go run node.go
```

Serve frontend (any static server):

```bash
cd frontend
python3 -m http.server 8090
```

Open `http://localhost:8090`.

## Kubernetes Demo (Minikube)

### 1) Start Minikube

```bash
minikube start
```

Optional for NetworkPolicy demo:

```bash
minikube addons enable calico
```

### 2) Build images inside Minikube Docker

```bash
eval "$(minikube -p minikube docker-env)"
docker build -t cap-demo-backend:latest backend
docker build -t cap-demo-frontend:latest frontend
```

### 3) Deploy

```bash
kubectl apply -f k8s/namespace.yaml
kubectl apply -f k8s/postgres.yaml
kubectl apply -f k8s/backend.yaml
kubectl apply -f k8s/frontend.yaml
```

Access dashboard:

```bash
minikube service -n cap-demo cap-dashboard --url
```

Open the returned URL in your browser.

### 4) Get backend pod service URLs for dashboard calls

```bash
minikube service -n cap-demo cap-node-0 --url
minikube service -n cap-demo cap-node-1 --url
minikube service -n cap-demo cap-node-2 --url
```

Use the returned URLs in dashboard node list.

### 5) Partition Simulation with Pods

Option A (application-level partition toggle from dashboard):

- Pick a node in "Partition" and block peer URLs.

Option B (network partition with Kubernetes NetworkPolicy):

```bash
./scripts/partition-demo.sh partition
```

Heal:

```bash
./scripts/partition-demo.sh heal
```

Notes:

- NetworkPolicy demo requires a plugin that enforces policy (for Minikube, enable `calico` addon).
- In `AP`, writes continue on isolated node and diverge.
- In `CP`, isolated node rejects writes while partitioned.

## Backend API

- `POST /write` `{ "key": "k", "value": "v" }`
- `GET /read`
- `GET /status`
- `GET /events`
- `POST /mode/AP` or `POST /mode/CP`
- `POST /partition` `{ "enabled": true, "blocked_peers": ["http://..."] }`
- `POST /heal`

# Local Kubernetes deployment

These manifests deploy the Type Rush backend to the Docker Desktop Kubernetes
context. They use local-only secrets and run PostgreSQL and Redis inside the
cluster. Do not reuse these secret values in ACK.

The local application images must exist in Docker Desktop's containerd image
store for the same architecture as the local Kubernetes node. The manifests
use versioned local tags for the services that change during client/room
development so Kubernetes does not reuse an older `:local` image.

## Deploy

```bash
kubectl apply -f k8s/local/00-namespace.yaml
kubectl apply -f k8s/local/10-infra.yaml
kubectl rollout status deployment/postgres -n type-rush --timeout=180s
kubectl rollout status deployment/redis -n type-rush --timeout=180s

kubectl delete job db-migrate -n type-rush --ignore-not-found
kubectl apply -f k8s/local/20-migrate.yaml
kubectl wait --for=condition=complete job/db-migrate -n type-rush --timeout=180s

kubectl apply -f k8s/local/30-apps.yaml
kubectl rollout status deployment/platform-api -n type-rush --timeout=180s
kubectl rollout status deployment/match-service -n type-rush --timeout=180s
kubectl rollout status deployment/room-server -n type-rush --timeout=180s
kubectl rollout status deployment/game-gateway -n type-rush --timeout=180s

docker build --platform linux/arm64 -t type-rush/match-service:online-v2 -f backend/Dockerfile --build-arg SERVICE=match-service .
docker build --platform linux/arm64 -t type-rush/room-server:online-v2 -f backend/Dockerfile --build-arg SERVICE=room-server .
docker build --platform linux/arm64 -t type-rush/frontend:online-v8 -f Dockerfile.frontend .
kubectl apply -f k8s/local/30-apps.yaml
kubectl apply -f k8s/local/40-frontend.yaml
kubectl rollout status deployment/frontend -n type-rush --timeout=180s
```

Docker Desktop's local load balancer exposes the three public services at:

```text
http://localhost:3000  browser client
http://localhost:8080  platform API
http://localhost:8081  match service
ws://localhost:8082    game gateway
```

## Inspect

```bash
kubectl get all,pvc -n type-rush
kubectl get events -n type-rush --sort-by=.metadata.creationTimestamp
kubectl logs -n type-rush deployment/room-server
```

## Remove

```bash
kubectl delete namespace type-rush
```

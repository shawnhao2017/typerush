FROM public.ecr.aws/docker/library/golang:1.24-alpine AS base
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download

FROM base AS test
COPY backend/ ./
RUN go vet ./... && go test ./...

FROM base AS build
ARG SERVICE
ARG TARGETOS=linux
ARG TARGETARCH
COPY backend/ ./
RUN test -d "./cmd/${SERVICE}"
RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build -trimpath -ldflags="-s -w" -o /out/service "./cmd/${SERVICE}"

FROM scratch AS runtime
ARG SERVICE
LABEL org.opencontainers.image.title="Type Rush ${SERVICE}"
LABEL org.opencontainers.image.source="type-rush"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/service /service
COPY app/word-banks.ts /etc/type-rush/word-banks.ts
USER 65532:65532
ENTRYPOINT ["/service"]

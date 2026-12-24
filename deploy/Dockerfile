# Multi-stage build. Pass --build-arg BINARY=api or BINARY=worker to select
# which command to build; the same Dockerfile produces both images.

FROM golang:1.27-alpine AS build
ARG BINARY=api
WORKDIR /src

# Cache module downloads.
COPY go.mod go.sum* ./
RUN go mod download

COPY . .

# Build a static binary with version metadata stamped in.
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
RUN CGO_ENABLED=0 go build \
    -ldflags "-s -w \
      -X github.com/Vaidehi2502/webhook-delivery/internal/version.Version=${VERSION} \
      -X github.com/Vaidehi2502/webhook-delivery/internal/version.Commit=${COMMIT} \
      -X github.com/Vaidehi2502/webhook-delivery/internal/version.Date=${DATE}" \
    -o /out/app ./cmd/${BINARY}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
USER nonroot:nonroot
ENTRYPOINT ["/app"]

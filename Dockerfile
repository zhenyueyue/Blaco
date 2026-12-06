# Stage 1: Build ultra-lean React static bundle
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build static zero-CGO Go binary with embedded frontend
FROM golang:1.26-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=web-builder /src/web/dist ./web/dist
ARG VERSION=0.1.0
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/blaco ./cmd/blaco

# Stage 3: Minimal runtime image (~20 MB total)
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/blaco /usr/local/bin/blaco
VOLUME ["/data"]
EXPOSE 8788
ENV BLACO_ADDR=":8788" \
    BLACO_DATA_DIR="/data"
ENTRYPOINT ["/usr/local/bin/blaco"]

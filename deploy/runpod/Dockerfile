# Build once, run anywhere a RunPod template can pull from.
FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hcminer ./cmd/hcminer

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/hcminer /usr/local/bin/hcminer
USER nonroot
ENTRYPOINT ["/usr/local/bin/hcminer"]
CMD ["mine"]

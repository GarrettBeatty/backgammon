# Build a small static binary, then ship it in a minimal image.
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /server ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /server /server
# Cloud Run sets PORT; 8080 is the default elsewhere.
EXPOSE 8080
ENTRYPOINT ["/server"]

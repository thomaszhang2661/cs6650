FROM golang:1.25-alpine AS build
WORKDIR /app
COPY go.mod *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /kvload .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /kvload /kvload
WORKDIR /out
ENTRYPOINT ["/kvload"]

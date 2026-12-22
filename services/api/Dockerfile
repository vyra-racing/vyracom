FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY migrations migrations
COPY services services
RUN CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /server ./services/api/cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /server /server
ENTRYPOINT ["/server"]

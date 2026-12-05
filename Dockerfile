# Builds the Atrui relay (`atrui serve-relay`) as a small container that runs on
# any host that takes a Dockerfile (Fly.io, Render, Railway, a VPS, ...).
#
#   docker build -t atrui-relay .
#   docker run -p 8080:8080 -e ATRUI_RELAY_PUBLIC_URL=https://app.atrui.tech atrui-relay
#
# The relay reads $PORT for the port to listen on (default 8080).

FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# No C compiler is needed: Atrui is pure Go, so the result runs on a bare image.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/atrui ./cmd/atrui

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/atrui /atrui
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/atrui", "serve-relay"]

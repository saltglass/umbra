# The dev stack's own parts (tools/stack): the swarm, prep, setup and the
# proxy, in one image. ffmpeg makes the swarm's test-pattern videos.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party ./third_party
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/stack ./tools/stack

FROM alpine:3.22
RUN apk add --no-cache ffmpeg
COPY --from=build /out/stack /usr/local/bin/stack
ENTRYPOINT ["stack"]

# Budowanie w trzech etapach: frontend → binarka Go → chudy obraz produkcyjny.
# Efekt końcowy to jeden plik wykonywalny ze wbudowanym frontendem
# plus katalog /app/data podpięty jako wolumen.
#
# Obraz budujemy na dwie architektury (linux/amd64 i linux/arm64 — ta druga
# to np. Raspberry Pi albo tani serwer ARM). Etapy 1 i 2 chodzą zawsze na
# architekturze maszyny budującej ($BUILDPLATFORM): frontend to statyczne pliki,
# a Go kompiluje krzyżowo przez GOOS/GOARCH. Dzięki temu nic nie jest
# emulowane przez QEMU, co przy npm i go build bywa kilkunastokrotnie wolniejsze.

# --- 1. Frontend -------------------------------------------------------------
FROM --platform=$BUILDPLATFORM node:24-alpine AS web

WORKDIR /app/web

# Najpierw same manifesty: dopóki się nie zmienią, Docker użyje cache'a
# i pominie ponowne pobieranie zależności przy każdej zmianie kodu.
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-fund --no-audit

COPY web/ ./
RUN npm run build

# --- 2. Serwer ---------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build

# TARGETOS i TARGETARCH ustawia BuildKit — to platforma, DLA której budujemy.
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=docker

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/
COPY --from=web /app/web/dist ./web/dist

# CGO_ENABLED=0 daje statyczną binarkę bez zależności od libc — dlatego
# w projekcie jest modernc.org/sqlite (SQLite przepisany na Go), a nie mattn/go-sqlite3.
# To też warunek kompilacji krzyżowej: z cgo potrzebny byłby kompilator C dla ARM.
# -s -w wycina tablice symboli i debug info, co ścina rozmiar o kilka MB.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/designfolio ./cmd/server

# Pusty katalog na dane, tworzony tutaj, żeby etap końcowy nie potrzebował RUN.
RUN mkdir -p /out/data

# --- 3. Obraz końcowy --------------------------------------------------------
FROM alpine:3.22

# Ten etap celowo NIE ma żadnego RUN: dla arm64 każde polecenie wymagałoby
# emulacji. Jeśli kiedyś trzeba będzie coś tu doinstalować, budowa wieloarchitekturowa
# będzie potrzebowała docker/setup-qemu-action w CI.
WORKDIR /app
COPY --from=build /out/designfolio /app/designfolio
COPY --from=build --chown=10001:10001 /out/data /app/data

# Użytkownik podany NUMEREM, nie nazwą. Kubernetes przy runAsNonRoot sprawdza,
# czy proces nie jest rootem — z nazwą ("app") nie umie tego zweryfikować
# i odmawia startu poda. UID jest stały, żeby prawa do plików na wolumenie
# były przewidywalne między przebudowami.
USER 10001:10001

# Wewnątrz kontenera musimy słuchać na 0.0.0.0 — 127.0.0.1 byłoby widoczne
# tylko z wnętrza kontenera. Ograniczenie dostępu robi mapowanie portu
# w docker-compose.yml (127.0.0.1:8080:8080) albo Service w Kubernetes.
ENV APP_ADDR=0.0.0.0:8080 \
    DATA_DIR=/app/data

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/app/designfolio"]

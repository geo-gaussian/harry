BINARY     := harry-potter
ALIASES    := hp harry potter
MODULE     := github.com/geo-gaussian/harry-potter
DESTDIR    ?= /usr/local/bin

.PHONY: build clean docs install uninstall vet fmt check-fmt check-yaml-ext check-docs check-docker-compat check-file-length check-inline-programs check-pr-size check-windows check-spelling check-spike-assets test coverage coverage-gate coverage-report e2e audit-tickets tidy

SPIKE_ASSETS ?= bin/spikes

build:
	@scripts/build.sh "$(MODULE)" "bin/$(BINARY)"

tidy:
	go mod tidy

clean:
	rm -rf bin/

docs:
	@go run ./cmd/hp-docgen --markdown docs/cli-reference.md --man-dir bin/man/man1

install: build
	@scripts/install.sh "bin/$(BINARY)" "$(DESTDIR)" "$(BINARY)" $(ALIASES)

uninstall:
	@scripts/uninstall.sh "$(DESTDIR)" "$(BINARY)" $(ALIASES)

vet:
	go vet ./...

fmt:
	gofmt -w .

check-fmt:
	@scripts/check-fmt.sh

check-yaml-ext:
	@scripts/check-yaml-ext.sh

check-docs:
	@scripts/check-docs.sh

check-docker-compat:
	@scripts/check-docker-compat.sh

check-file-length:
	@scripts/check-file-length.sh

check-inline-programs:
	@scripts/check-inline-programs.sh

check-pr-size:
	@BASE_REF="$(BASE)" HEAD_REF="$(HEAD)" scripts/check-pr-size.sh

check-windows:
	@scripts/check-windows.sh

check-spelling:
	pnpm run lint:spelling

check-spike-assets:
	@scripts/check-spike-assets.sh "$(SPIKE_ASSETS)"

test:
	go test -race -count=1 ./...

coverage:
	go test -race -count=1 -coverprofile=coverage.out -covermode=atomic ./...

coverage-gate: coverage
	@scripts/coverage-gate.sh coverage.out

coverage-report: coverage
	@scripts/coverage-report.sh coverage.out

e2e:
	@scripts/e2e.sh

audit-tickets:
	@scripts/audit-tickets.sh

.DEFAULT_GOAL := build

BINARY     := harry
ALIASES    := hp
MODULE     := github.com/geo-gaussian/harry
DESTDIR    ?= /usr/local/bin

.PHONY: build clean docs install uninstall vet fmt check-fmt check-yaml-ext check-docs
.PHONY: check-docker-compat check-file-length check-line-length check-inline-programs
.PHONY: check-pr-size check-windows check-spelling check-spike-assets test coverage
.PHONY: coverage-gate coverage-report e2e audit-tickets audit-phase-exit tidy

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
	@scripts/quality-checks/formatting.sh

check-yaml-ext:
	@scripts/quality-checks/file-extensions.sh

check-docs:
	@scripts/quality-checks/documentation-links.sh

check-docker-compat:
	@scripts/quality-checks/docker-compatibility.sh

check-file-length:
	@scripts/quality-checks/file-lengths.sh

check-line-length:
	@scripts/quality-checks/line-lengths.sh

check-inline-programs:
	@scripts/quality-checks/inline-programs.sh

BASE ?= $(if $(BASE_REF),$(BASE_REF),$(if $(GITHUB_BASE_REF),origin/$(GITHUB_BASE_REF),origin/main))
HEAD ?= $(if $(HEAD_REF),$(HEAD_REF),HEAD)

check-pr-size:
	@scripts/quality-checks/pull-request-size.sh --base "$(BASE)" --head "$(HEAD)"

check-windows:
	@scripts/quality-checks/windows-build.sh

check-spelling:
	pnpm run lint:spelling

check-spike-assets:
	@scripts/quality-checks/sensitive-assets.sh "$(SPIKE_ASSETS)"

test:
	go test -race -count=1 ./...

coverage:
	go test -race -count=1 -coverprofile=coverage.out -covermode=atomic ./...

coverage-gate: coverage
	@scripts/quality-checks/coverage-gate.sh coverage.out

coverage-report: coverage
	@scripts/quality-checks/coverage-report.sh coverage.out

e2e:
	@scripts/e2e.sh

audit-tickets:
	@scripts/quality-checks/ticket-audit.sh

audit-phase-exit:
	@scripts/quality-checks/ticket-audit.sh
	@scripts/quality-checks/phase-exit-audit.sh "$(PHASE)"

.DEFAULT_GOAL := build

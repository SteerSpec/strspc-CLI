.PHONY: build test test-online cover lint fmt install-hooks clean strspc-lint vulncheck depcheck

VERSION ?= dev
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
BRANCH  := $(shell git rev-parse --abbrev-ref HEAD 2>/dev/null || echo "unknown")
LDFLAGS := -s -w \
	-X main.Version=$(VERSION) \
	-X main.GitCommit=$(COMMIT) \
	-X main.BuildTime=$(DATE) \
	-X main.GitBranch=$(BRANCH)

build:
	go build -ldflags "$(LDFLAGS)" -o strspc ./src

test:
	go test -race ./...

# test-online fetches every URL strspc prints (src/cmd/links_online_test.go);
# the Links workflow runs it. make test stays offline.
test-online:
	go test -tags online -count=1 -run '^TestOnline' ./src/cmd/

# cover runs the tests the way CI does and fails below the coverage CONV-005 requires.
COVER_MIN ?= 95
cover:
	go test -race -coverprofile=coverage.out ./...
	scripts/coverage-gate.sh coverage.out $(COVER_MIN)

lint:
	golangci-lint run

# vulncheck and depcheck enforce the dependency time frames in SECURITY.md;
# the Security workflow runs them. GOVULNCHECK_VERSION and DEP_MAX_AGE_DAYS
# are the single source of the version and the update time frame.
GOVULNCHECK_VERSION ?= v1.9.0
vulncheck:
	go version
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

DEP_MAX_AGE_DAYS ?= 30
depcheck:
	scripts/dep-age-gate.sh $(DEP_MAX_AGE_DAYS)

fmt:
	golangci-lint fmt

# install-hooks writes where git looks for hooks: .git/hooks in a clone, the
# common directory's hooks in a worktree, where .git is a file.
install-hooks:
	@hooks="$$(git rev-parse --git-path hooks)" && \
	mkdir -p "$$hooks" && \
	cp scripts/commit-msg "$$hooks/commit-msg" && \
	chmod +x "$$hooks/commit-msg" && \
	echo "installed $$hooks/commit-msg"

strspc-lint: build
	./strspc lint rules/

clean:
	rm -f strspc coverage.out
	rm -rf dist/

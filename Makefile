# Development tasks. `make check` runs what CI runs; run it before committing.
#
# The dev stack works with Docker or Podman. COMPOSE is `docker compose` when
# docker is installed and `podman compose` otherwise; set it to choose:
#
#   make check COMPOSE="podman compose"

COMPOSE ?= $(if $(shell command -v docker 2>/dev/null),docker compose,podman compose)
COMPOSE_FILE := dev/docker-compose.yml
# Which LiteLLM the stack runs: `pinned`, the release the compose file names,
# or `lts`, LiteLLM's LTS line (dev/litellm-lts.yml). CI tests against both.
LITELLM ?= pinned
ifeq ($(filter pinned lts,$(LITELLM)),)
$(error LITELLM must be pinned or lts, not "$(LITELLM)")
endif
COMPOSE_FILES := -f $(COMPOSE_FILE)$(if $(filter lts,$(LITELLM)), -f dev/litellm-lts.yml)
# Which services `make up` starts; empty means all of them.
SERVICES ?=
LITELLM_URL := http://localhost:4000

.PHONY: check fmt vet test build e2e browser browser-install up down seed website website-assets website-serve

check: fmt vet test build e2e browser

fmt:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "These files need gofmt:"; echo "$$unformatted"; exit 1; \
	fi

# The e2e and browser tests only build with their tags, so they are vetted in
# a second run; both at once, since they are in packages of their own.
vet:
	go vet ./...
	go vet -tags e2e,browser ./...

test:
	go test -race ./...

# The image builds with CGO disabled; building that way here catches a
# cgo-only dependency before it reaches the registry.
build:
	CGO_ENABLED=0 go build ./...

# Only the end-to-end tests: `test` already ran the packages' unit tests.
e2e: up
	go test -tags e2e -race -run '^TestE2E' ./internal/litellm/ ./internal/limitsync/

# The pages in Chromium, against an instance the tests seed for themselves.
# They need the OIDC mock as well as LiteLLM, and `make browser-install` once.
# -count=1: the tests build the server at run time, so go test's cache would
# not notice a change to it and report an old result.
browser: up
	go test -tags browser -count=1 ./internal/browsertest/

# The Playwright driver and Chromium's headless shell, into ~/.cache. CI adds
# --with-deps for the system libraries, which only works on Debian and Ubuntu.
PLAYWRIGHT := go run github.com/mxschmitt/playwright-go/cmd/playwright
browser-install:
	$(PLAYWRIGHT) install --only-shell $(PLAYWRIGHT_FLAGS) chromium

# Readiness is polled here rather than left to `up --wait`, so it does not
# depend on the compose implementation supporting that flag.
up:
	$(COMPOSE) $(COMPOSE_FILES) up -d $(SERVICES)
	@echo "Waiting for LiteLLM (the first start takes a minute or two)..."
	@for i in $$(seq 1 90); do \
		curl -fs -o /dev/null $(LITELLM_URL)/health/readiness && exit 0; \
		sleep 2; \
	done; \
	echo "LiteLLM did not become ready; see '$(COMPOSE) $(COMPOSE_FILES) logs litellm'"; \
	exit 1

down:
	$(COMPOSE) $(COMPOSE_FILES) down

# An instance of its own on http://127.0.0.1:8090, filled with users, profiles,
# keys and usage, until Ctrl-C. See dev/README.md.
seed: up
	go run ./dev/seed

# The website and documentation (docs/, built with Zensical; the pages are in
# docs/content). Not part of `make check`, which needs no Python; CI builds
# the site in its own workflow. The fonts and icons the app serves are copied
# in from web/static, and the social preview from docs/brand, so there is one
# copy of each in the repository.
WEBSITE_VENV := docs/.venv
ZENSICAL := $(WEBSITE_VENV)/bin/zensical
WEBSITE_ASSETS := docs/content/assets

$(ZENSICAL): docs/requirements.txt
	python3 -m venv $(WEBSITE_VENV)
	$(WEBSITE_VENV)/bin/pip install -q -r docs/requirements.txt
	@touch $@

website-assets:
	rm -rf $(WEBSITE_ASSETS)
	mkdir -p $(WEBSITE_ASSETS)/fonts
	cp web/static/fonts/* $(WEBSITE_ASSETS)/fonts/
	cp web/static/favicon.svg web/static/favicon.ico web/static/apple-touch-icon.png $(WEBSITE_ASSETS)/
	cp docs/brand/social-preview.png $(WEBSITE_ASSETS)/

# --strict fails the build on a broken link or a missing file.
website: $(ZENSICAL) website-assets
	cd docs && ../$(ZENSICAL) build --clean --strict

website-serve: $(ZENSICAL) website-assets
	cd docs && ../$(ZENSICAL) serve

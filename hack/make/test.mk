##@ 🧪 Test

ROOT_DIR ?= $(shell git -C $(CURDIR) rev-parse --show-toplevel)

E2E_COMPOSE := docker compose -f $(ROOT_DIR)/e2e/docker-compose.yml -p gctl-e2e

.PHONY: test
test: ## Run unit tests
	@echo "Running unit tests ..."
	@cd $(ROOT_DIR) && go test ./...

.PHONY: test-cover
test-cover: ## Run unit tests with coverage and generate cover.html
	@echo "Running unit tests with coverage ..."
	@cd $(ROOT_DIR) && go test -coverprofile=cover.out ./...
	@cd $(ROOT_DIR) && go tool cover -html=cover.out -o cover.html

.PHONY: e2e-up
e2e-up: ## Start the e2e infra in the background and wait until every service is healthy
	@echo "Starting e2e infra ..."
	@$(E2E_COMPOSE) up -d --wait

.PHONY: e2e-down
e2e-down: ## Stop and remove the e2e infra and its volumes
	@echo "Stopping e2e infra ..."
	@$(E2E_COMPOSE) down -v

.PHONY: test-e2e
test-e2e: ## Run e2e tests against an already-running infra (call e2e-up first)
	@echo "Running e2e tests ..."
	@cd $(ROOT_DIR) && go test -tags e2e -v -timeout 10m ./e2e/

.PHONY: e2e
e2e: ## One-shot e2e cycle: start infra, run tests, always tear down (intended for CI)
	@$(E2E_COMPOSE) up -d --wait
	@cd $(ROOT_DIR) && go test -tags e2e -v -timeout 10m ./e2e/ ; STATUS=$$? ; $(E2E_COMPOSE) down -v ; exit $$STATUS

.PHONY: test-agentux
test-agentux: ## Run the agent-UX suite: real binaries against the gammafake replay server, no stack needed
	@echo "Running agent-UX tests ..."
	@cd $(ROOT_DIR) && go test -tags agentux -count=1 -timeout 10m ./e2e/agentux/...

# A live run must not be suspended by host idle sleep: a suspended run outlives
# the 10-minute confirm tokens it minted before the sleep (run f0931ca7). On
# macOS the suite runs under caffeinate -i; elsewhere it runs as is.
E2E_NOSLEEP := $(shell command -v caffeinate >/dev/null 2>&1 && echo caffeinate -i)

.PHONY: test-e2e-gamma
test-e2e-gamma: ## Run gctl ai e2e through the safety proxy; credentials from GCTL_APIM_URL/GCTL_APIM_TOKEN only; evidence under E2E_EVIDENCE_DIR (default: $TMPDIR/gctl-e2e-runs)
	@echo "Running gctl ai e2e tests (E2E_MODE=$${E2E_MODE:-readonly}) ..."
	@cd $(ROOT_DIR) && $(E2E_NOSLEEP) go test -tags e2e_gamma -count=1 -v -timeout 20m ./e2e/ai/... $(if $(RUN),-run '$(RUN)',)

.PHONY: e2e-gamma-sweep
e2e-gamma-sweep: ## List the dr-e2e-<runid8>- objects of run E2E_RUN_ID (dry run); SWEEP=1 deletes them (needs E2E_MODE=write)
	@cd $(ROOT_DIR) && E2E_RUN_SWEEP=1 SWEEP=$${SWEEP:-0} go test -tags e2e_gamma -count=1 -v -run 'TestSweep$$' ./e2e/ai/...

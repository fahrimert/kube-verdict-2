KIND_VERSION := v0.33.0
LINT_VERSION := 2.16.0
LINT_SHA256  := 9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758
LINT_NAME    := golangci-lint-$(LINT_VERSION)-linux-amd64
DEMO_IMAGE   := kube-verdict-2/demo:dev
MANIFESTS    := demo/manifests
DEMO_FLAGS   := --baseline $(MANIFESTS)/baseline.yaml --service $(MANIFESTS)/service.yaml \
	--patch $(MANIFESTS)/patch-a.yaml --patch $(MANIFESTS)/patch-b.yaml

.PHONY: tools build check lint e2e demo-image demo

tools: ## Install pinned tools into ./bin
	GOBIN="$(CURDIR)/bin" go install sigs.k8s.io/kind@$(KIND_VERSION)
	curl -sSfL -o bin/lint.tar.gz https://github.com/golangci/golangci-lint/releases/download/v$(LINT_VERSION)/$(LINT_NAME).tar.gz
	echo "$(LINT_SHA256)  bin/lint.tar.gz" | sha256sum -c -
	tar -xzf bin/lint.tar.gz -C bin --strip-components=1 $(LINT_NAME)/golangci-lint
	rm bin/lint.tar.gz

build: ## Build the CLI
	go build -trimpath -o bin/kube-verdict-2 ./cmd/kube-verdict-2

check: ## Formatting, vet and unit tests
	@test -z "$$(gofmt -l cmd internal demo test)" || { gofmt -l cmd internal demo test; exit 1; }
	go vet -tags e2e ./...
	go test -race ./...

lint: ## Static analysis
	bin/golangci-lint run --build-tags e2e ./...

e2e: build demo-image ## Test against real Kind clusters, at most two at a time
	go test -tags e2e -count=1 -parallel 2 -timeout 8m -v ./test/e2e

demo-image: ## Build the demo image
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/demo-image/demo ./demo/app
	docker build --quiet --platform linux/amd64 --provenance=false -t $(DEMO_IMAGE) -f demo/app/Dockerfile bin/demo-image

demo: build demo-image ## Verify both demo patches in a throwaway cluster
	@# Exit code 1 means a candidate failed. Patch A is supposed to.
	bin/kube-verdict-2 run $(DEMO_FLAGS) || [ $$? -eq 1 ]

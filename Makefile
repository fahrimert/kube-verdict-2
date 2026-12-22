KIND_VERSION := v0.33.0
LINT_VERSION := 2.16.0
LINT_SHA256  := 9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758
LINT_NAME    := golangci-lint-$(LINT_VERSION)-linux-amd64
DEMO_IMAGE   := kube-verdict-2/demo:dev

.PHONY: tools check lint demo-image demo-up demo-baseline demo-a demo-b demo-down

tools: ## Install pinned tools into ./bin
	GOBIN="$(CURDIR)/bin" go install sigs.k8s.io/kind@$(KIND_VERSION)
	curl -sSfL -o bin/lint.tar.gz https://github.com/golangci/golangci-lint/releases/download/v$(LINT_VERSION)/$(LINT_NAME).tar.gz
	echo "$(LINT_SHA256)  bin/lint.tar.gz" | sha256sum -c -
	tar -xzf bin/lint.tar.gz -C bin --strip-components=1 $(LINT_NAME)/golangci-lint
	rm bin/lint.tar.gz

check: ## Formatting, vet and unit tests
	@test -z "$$(gofmt -l cmd internal demo 2>/dev/null)" || { gofmt -l cmd internal demo 2>/dev/null; exit 1; }
	go vet ./...
	go test -race ./...

lint: ## Static analysis
	bin/golangci-lint run ./...

demo-image: ## Build the demo image
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/demo-image/demo ./demo/app
	docker build --platform linux/amd64 --provenance=false -t $(DEMO_IMAGE) -f demo/app/Dockerfile bin/demo-image

demo-up: demo-image ## Create the throwaway test cluster
	hack/manual-demo.sh up

demo-baseline demo-a demo-b: demo-%: ## Run one case and print what happened
	hack/manual-demo.sh $*

demo-down: ## Delete the throwaway test cluster
	hack/manual-demo.sh down

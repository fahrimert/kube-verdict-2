KIND_VERSION := v0.33.0
DEMO_IMAGE   := kube-verdict-2/demo:dev

.PHONY: tools check demo-image demo-up demo-baseline demo-a demo-b demo-down

tools: ## Install pinned tools into ./bin
	GOBIN="$(CURDIR)/bin" go install sigs.k8s.io/kind@$(KIND_VERSION)

check: ## Formatting, vet and unit tests
	@test -z "$$(gofmt -l cmd internal demo 2>/dev/null)" || { gofmt -l cmd internal demo 2>/dev/null; exit 1; }
	go vet ./...
	go test -race ./...

demo-image: ## Build the demo image
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/demo-image/demo ./demo/app
	docker build --platform linux/amd64 --provenance=false -t $(DEMO_IMAGE) -f demo/app/Dockerfile bin/demo-image

demo-up: demo-image ## Create the throwaway test cluster
	hack/manual-demo.sh up

demo-baseline demo-a demo-b: demo-%: ## Run one case and print what happened
	hack/manual-demo.sh $*

demo-down: ## Delete the throwaway test cluster
	hack/manual-demo.sh down

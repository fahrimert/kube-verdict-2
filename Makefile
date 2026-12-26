KIND_VERSION    := v0.33.0
LINT_VERSION    := 2.16.0
KYVERNO_VERSION := v1.20.0
CONTROLLER_GEN_VERSION := v0.22.0
SETUP_ENVTEST_VERSION  := v0.25.3
ENVTEST_K8S_VERSION    := 1.36.2

LINT_SHA256    := 9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758
KYVERNO_SHA256 := 06b8f3ca7b5626473be8fb4d343ad54ab84e317142766f72420e7d44b80942e2
KYVERNO_TAR    := kyverno-cli_$(KYVERNO_VERSION)_linux_x86_64.tar.gz
LINT_NAME      := golangci-lint-$(LINT_VERSION)-linux-amd64

DEMO_IMAGE      := kube-verdict-2/demo:dev
DEMO_ROOT_IMAGE := kube-verdict-2/demo-root:dev
DEMO_V2_IMAGE   := kube-verdict-2/demo-v2:dev
OPERATOR_IMAGE  := kube-verdict-2/operator:dev
MANIFESTS       := demo/manifests
DEMO_FLAGS      := --policy require-ro-rootfs --baseline $(MANIFESTS)/baseline.yaml --service $(MANIFESTS)/service.yaml \
	--patch $(MANIFESTS)/patch-a.yaml --patch $(MANIFESTS)/patch-b.yaml
NONROOT_FLAGS   := --policy require-run-as-nonroot --baseline $(MANIFESTS)/baseline-root.yaml --service $(MANIFESTS)/service.yaml \
	--patch $(MANIFESTS)/patch-c.yaml --patch $(MANIFESTS)/patch-d.yaml --patch $(MANIFESTS)/patch-e.yaml

.PHONY: tools generate build check lint e2e e2e-cli e2e-operator demo-image demo demo-propose demo-nonroot operator-image install uninstall

tools: ## Install pinned tools into ./bin
	GOBIN="$(CURDIR)/bin" go install sigs.k8s.io/kind@$(KIND_VERSION)
	GOBIN="$(CURDIR)/bin" go install sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_GEN_VERSION)
	GOBIN="$(CURDIR)/bin" go install sigs.k8s.io/controller-runtime/tools/setup-envtest@$(SETUP_ENVTEST_VERSION)
	bin/setup-envtest use $(ENVTEST_K8S_VERSION) --bin-dir bin/envtest
	curl -sSfL -o bin/lint.tar.gz https://github.com/golangci/golangci-lint/releases/download/v$(LINT_VERSION)/$(LINT_NAME).tar.gz
	echo "$(LINT_SHA256)  bin/lint.tar.gz" | sha256sum -c -
	tar -xzf bin/lint.tar.gz -C bin --strip-components=1 $(LINT_NAME)/golangci-lint
	rm bin/lint.tar.gz
	curl -sSfL -o bin/kyverno.tar.gz https://github.com/kyverno/kyverno/releases/download/$(KYVERNO_VERSION)/$(KYVERNO_TAR)
	echo "$(KYVERNO_SHA256)  bin/kyverno.tar.gz" | sha256sum -c -
	tar -xzf bin/kyverno.tar.gz -C bin kyverno
	rm bin/kyverno.tar.gz

generate: ## Generate API code and the CRD from the Go types
	bin/controller-gen object crd paths=./api/... output:crd:dir=config/crd

build: ## Build the CLI and the operator
	go build -trimpath -o bin/ ./cmd/...

check: generate ## Formatting, vet, unit tests, and tests against Kyverno and a local API server
	@test -z "$$(gofmt -l api cmd internal demo test)" || { gofmt -l api cmd internal demo test; exit 1; }
	go vet -tags e2e,envtest,kyverno ./...
	KUBEBUILDER_ASSETS="$$(bin/setup-envtest use $(ENVTEST_K8S_VERSION) --bin-dir "$(CURDIR)/bin/envtest" --installed-only --print path)" go test -race -tags envtest,kyverno ./...

lint: ## Static analysis
	bin/golangci-lint run --build-tags e2e,envtest,kyverno ./...

e2e: build demo-image operator-image ## Test against real Kind clusters, at most three at a time
	$(MAKE) --jobs=2 --output-sync=target --keep-going e2e-cli e2e-operator

e2e-cli: # part of e2e
	go test -tags e2e -count=1 -parallel 1 -timeout 8m -v -skip '^TestOperator$$' ./test/e2e

e2e-operator: # part of e2e
	go test -tags e2e -count=1 -timeout 8m -v -run '^TestOperator$$' ./test/e2e

demo-image: ## Build the demo image, and variants that run as root or write elsewhere
	mkdir -p bin/demo-image/empty
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/demo-image/demo ./demo/app
	docker build --quiet --platform linux/amd64 --provenance=false -t $(DEMO_IMAGE) -f demo/app/Dockerfile bin/demo-image
	docker build --quiet --platform linux/amd64 --provenance=false --target v2 -t $(DEMO_V2_IMAGE) -f demo/app/Dockerfile bin/demo-image
	docker build --quiet --platform linux/amd64 --provenance=false --build-arg UID=0 -t $(DEMO_ROOT_IMAGE) -f demo/app/Dockerfile bin/demo-image

operator-image: ## Build the operator image
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s -o bin/operator-image/operator ./cmd/kube-verdict-2-operator
	ln -f bin/kyverno bin/operator-image/kyverno
	docker build --quiet --platform linux/amd64 --provenance=false -t $(OPERATOR_IMAGE) -f cmd/kube-verdict-2-operator/Dockerfile bin/operator-image

install: build demo-image operator-image ## Run the operator in two local clusters that stay
	bin/kube-verdict-2 install
	bin/kube-verdict-2 load-image $(DEMO_IMAGE)
	bin/kube-verdict-2 load-image $(DEMO_ROOT_IMAGE)

uninstall: build ## Delete both clusters again
	bin/kube-verdict-2 uninstall

demo: build demo-image ## Verify both demo patches in a throwaway cluster
	@# Exit code 1 means a candidate failed. Patch A is supposed to.
	bin/kube-verdict-2 run $(DEMO_FLAGS) || [ $$? -eq 1 ]

demo-propose: build demo-image ## Search for a patch with recorded answers; no model is asked
	bin/kube-verdict-2 propose --policy require-ro-rootfs --baseline $(MANIFESTS)/baseline-v2.yaml \
		--service $(MANIFESTS)/service.yaml --answers demo/answers/v2.json

demo-nonroot: build demo-image ## Verify three patches for a container that runs as root
	@# Patches C and E are supposed to fail.
	bin/kube-verdict-2 run $(NONROOT_FLAGS) || [ $$? -eq 1 ]

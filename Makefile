# VERSION is the development-only identity used by local builds and generation.
# The shared publisher supplies an explicit reserved VERSION for every release;
# this default is never a release counter and must not be bumped on main.
VERSION ?= 0.14.1-alpha.1

# CHANNELS define the bundle channels used in the bundle.
# Add a new line here if you would like to change its default config. (E.g CHANNELS = "candidate,fast,stable")
# To re-generate a bundle for other specific channels without changing the standard setup, you can:
# - use the CHANNELS as arg of the bundle target (e.g make bundle CHANNELS=candidate,fast,stable)
# - use environment variables to overwrite this value (e.g export CHANNELS="candidate,fast,stable")
CHANNELS ?= alpha
ifneq ($(origin CHANNELS), undefined)
BUNDLE_CHANNELS := --channels=$(CHANNELS)
endif

# DEFAULT_CHANNEL defines the default channel used in the bundle.
# Add a new line here if you would like to change its default config. (E.g DEFAULT_CHANNEL = "stable")
# To re-generate a bundle for any other default channel without changing the default setup, you can:
# - use the DEFAULT_CHANNEL as arg of the bundle target (e.g make bundle DEFAULT_CHANNEL=stable)
# - use environment variables to overwrite this value (e.g export DEFAULT_CHANNEL="stable")
DEFAULT_CHANNEL ?= alpha
ifneq ($(origin DEFAULT_CHANNEL), undefined)
BUNDLE_DEFAULT_CHANNEL := --default-channel=$(DEFAULT_CHANNEL)
endif
BUNDLE_METADATA_OPTS ?= $(BUNDLE_CHANNELS) $(BUNDLE_DEFAULT_CHANNEL)

# IMAGE_TAG_BASE defines the docker.io namespace and part of the image name for remote images.
# This variable is used to construct full image tags for bundle and catalog images.
#
# For example, running 'make bundle-build bundle-push catalog-build catalog-push' will build and push both
# quay.io/3scale/marin3r-bundle:$VERSION and quay.io/3scale/marin3r-catalog:$VERSION.
IMAGE_TAG_BASE ?= quay.io/3scale-sre/marin3r

# BUNDLE_IMG defines the image:tag used for the bundle.
# You can use it as an arg. (E.g make bundle-build BUNDLE_IMG=<some-registry>/<project-name-bundle>:<tag>)
BUNDLE_IMG ?= $(IMAGE_TAG_BASE)-bundle:v$(VERSION)

# BUNDLE_GEN_FLAGS are the flags passed to the operator-sdk generate bundle command
BUNDLE_GEN_FLAGS ?= -q --overwrite --version $(VERSION) $(BUNDLE_METADATA_OPTS)

# USE_IMAGE_DIGESTS defines if images are resolved via tags or digests
# You can enable this value if you would like to use SHA Based Digests
# To enable set flag to true
USE_IMAGE_DIGESTS ?= false
ifeq ($(USE_IMAGE_DIGESTS), true)
    BUNDLE_GEN_FLAGS += --use-image-digests
endif

# Image URL to use all building/pushing image targets
IMG ?= $(IMAGE_TAG_BASE):v$(VERSION)

# Get the currently used golang install path (in GOPATH/bin, unless GOBIN is set)
ifeq (,$(shell go env GOBIN))
GOBIN=$(shell go env GOPATH)/bin
else
GOBIN=$(shell go env GOBIN)
endif

# CONTAINER_TOOL defines the container tool to be used for building images.
# Be aware that the target commands are only tested with Docker which is
# scaffolded by default. However, you might want to replace it to use other
# tools. (i.e. podman)
CONTAINER_TOOL ?= podman

# Setting SHELL to bash allows bash commands to be executed by recipes.
# This is a requirement for 'setup-envtest.sh' in the test target.
# Options are set to exit when a recipe line exits non-zero or a piped command fails.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

# Temp files directory
TMP := tmp

all: build

##@ General

# The help target prints out all targets with their descriptions organized
# beneath their categories. The categories are represented by '##@' and the
# target descriptions by '##'. The awk commands is responsible for reading the
# entire set of makefiles included in this invocation, looking for lines of the
# file as xyz: ## something, and then pretty-format the target and help. Then,
# if there's a line with ##@ something, that gets pretty-printed as a category.
# More info on the usage of ANSI control characters for terminal formatting:
# https://en.wikipedia.org/wiki/ANSI_escape_code#SGR_parameters
# More info on the awk command:
# http://linuxcommand.org/lc3_adv_awk.php

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

# Target to print make variables
print-%  : ; @echo $($*)

##@ Development
.PHONY: update-generated
update-generated: ## Regenerate all tracked source-derived outputs at the development identity.
	$(MAKE) vendor VERSION=0.0.0-dev IMG=$(IMAGE_TAG_BASE):v0.0.0-dev
	$(MAKE) go-generate VERSION=0.0.0-dev IMG=$(IMAGE_TAG_BASE):v0.0.0-dev
	$(MAKE) generate VERSION=0.0.0-dev IMG=$(IMAGE_TAG_BASE):v0.0.0-dev
	$(MAKE) manifests VERSION=0.0.0-dev IMG=$(IMAGE_TAG_BASE):v0.0.0-dev
	$(MAKE) fmt VERSION=0.0.0-dev IMG=$(IMAGE_TAG_BASE):v0.0.0-dev
	$(MAKE) vendor VERSION=0.0.0-dev IMG=$(IMAGE_TAG_BASE):v0.0.0-dev
	$(MAKE) refdocs VERSION=0.0.0-dev IMG=$(IMAGE_TAG_BASE):v0.0.0-dev

.PHONY: verify-generated
verify-generated: update-generated ## Fail if tracked files differ from HEAD or nonignored new files remain.
	@if ! git diff --exit-code HEAD -- || ! git diff --cached --exit-code HEAD -- || [ -n "$$(git ls-files --others --exclude-standard)" ]; then \
		echo "Generated source is out of date. Run make update-generated and commit the results."; \
		git status --short; \
		exit 1; \
	fi


.PHONY: manifests
manifests: go.work controller-gen ## Generate WebhookConfiguration, ClusterRole and CustomResourceDefinition objects.
	$(CONTROLLER_GEN) rbac:roleName=manager-role crd webhook paths="./...;./api/..." output:crd:artifacts:config=config/crd/bases

.PHONY: generate
generate: go.work controller-gen ## Generate code containing DeepCopy, DeepCopyInto, and DeepCopyObject method implementations.
	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./...;./api/..."

.PHONY: fmt
fmt: go.work ## Run go fmt against code.
	go fmt ./...
	cd api && go fmt ./...

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...


.PHONY: lint
lint: golangci-lint ## Run golangci-lint linter
	$(GOLANGCI_LINT) run --timeout=5m

.PHONY: lint-fix
lint-fix: golangci-lint ## Run golangci-lint linter and perform fixes
	$(GOLANGCI_LINT) run --fix

.PHONY: lint-config
lint-config: golangci-lint ## Verify golangci-lint linter configuration
	$(GOLANGCI_LINT) config verify

.PHONY: go-generate
go-generate: gen-pkg-version gen-pkg-image gen-pkg-envoy-proto
	cd api && IMAGE=$(IMG) VERSION=$(VERSION) PATH=$$PATH:$$PWD/../bin go generate ./...
.PHONY=gen-pkg-envoy-proto
gen-pkg-envoy-proto: export TARGET_PATH = $(PWD)/bin
gen-pkg-envoy-proto: ## builds the gen-pkg-envoy-proto binary
	 cd generators/pkg-envoy-proto && go build -o $${TARGET_PATH}/gen-pkg-envoy-proto main.go

.PHONY: gen-pkg-version
gen-pkg-version: export TARGET_PATH = $(PWD)/bin
gen-pkg-version: ## builds the gen-pkg-version binary
	 cd generators/pkg-version && go build -o $${TARGET_PATH}/gen-pkg-version main.go

.PHONY: gen-pkg-image
gen-pkg-image: export TARGET_PATH = $(PWD)/bin
gen-pkg-image: ## builds the gen-pkg-image binary
	 cd generators/pkg-image && go build -o $${TARGET_PATH}/gen-pkg-image main.go

# go.work is gitignored: Dependabot refuses to update a workspace whose modules
# vendor ("Vendored workspaces are not yet supported"), and both the root and api/
# modules do. The recipes that cross module boundaries (unit tests, `go work sync`)
# create one on demand instead, so local and CI runs stay identical.
GO_WORK_MODULES = . ./api ./generators/pkg-envoy-proto ./generators/pkg-image ./generators/pkg-version

go.work:
	go work init $(GO_WORK_MODULES)

.PHONY: vendor
vendor: go.work
	go work sync
	cd api && GOWORK=off go mod tidy && GOWORK=off go mod vendor
	cd generators/pkg-envoy-proto && GOWORK=off go mod tidy
	cd generators/pkg-image && GOWORK=off go mod tidy
	cd generators/pkg-version && GOWORK=off go mod tidy
	GOWORK=off go mod tidy && GOWORK=off go mod vendor

##@ Test

TEST_PKG = ./api/... ./internal/... ./test/e2e/util/...
COVERPKG = $(shell go list ./... | grep -v test | xargs printf '%s,')
COVERPROFILE = coverprofile.out

GINKGO_FLAGS =

TEST_DEBUG ?= false
ifeq ($(TEST_DEBUG), true)
GINKGO_FLAGS += -v
else
GINKGO_FLAGS += -p
endif

TEST_GH_ACTIONS_OUTPUT ?= false
ifeq ($(TEST_GH_ACTIONS_OUTPUT), true)
GINKGO_FLAGS += --github-output
endif


.PHONY: test
test: go.work manifests generate fmt vet envtest ginkgo ## Run tests.
	KUBEBUILDER_ASSETS="$(shell $(ENVTEST) use $(ENVTEST_K8S_VERSION) --bin-dir $(LOCALBIN) -p path)" \
		$(GINKGO) $(GINKGO_FLAGS) -procs=$(shell nproc) -coverprofile=$(COVERPROFILE) -coverpkg=$(COVERPKG) $(TEST_PKG) | \
		grep -v "warning: no packages being tested depend on matches for pattern"
	$(MAKE) fix-cover && go tool cover -func=$(COVERPROFILE) | awk '/total/{print $$3}'

.PHONY: fix-cover
fix-cover:
	tmpfile=$$(mktemp) && grep -v "_generated.deepcopy.go" $(COVERPROFILE) > $${tmpfile} && cat $${tmpfile} > $(COVERPROFILE) && rm -f $${tmpfile}

# Every lane owns its infrastructure; Go owns candidate builds, installation,
# namespace allocation and diagnostics. Parallelism is passed only to Ginkgo.
# Preserve explicit CPU scaling in CI; native -p also depends on GOMAXPROCS.
E2E_PARALLELISM ?= $(shell nproc)
RAISE_INOTIFY ?= false
E2E_INOTIFY_STATE ?= $(abspath $(TMP)/e2e-inotify-state)
E2E_RUN_ID := $(if $(E2E_RUN_ID),$(E2E_RUN_ID),$(shell date -u +%Y%m%d-%H%M%S)-$(shell od -An -N4 -tx1 /dev/urandom | tr -d ' \n'))
override E2E_ARTIFACTS := $(abspath $(if $(E2E_ARTIFACTS),$(E2E_ARTIFACTS),$(TMP)/e2e/$(E2E_RUN_ID)))
override E2E_KUBECONFIG := $(E2E_ARTIFACTS)/kubeconfig
E2E_CLUSTER_NAME := $(if $(E2E_CLUSTER_NAME),$(E2E_CLUSTER_NAME),marin3r-e2e-$(E2E_RUN_ID))
E2E_REGISTRY_NAME := marin3r-e2e-registry-$(E2E_RUN_ID)
override E2E_INFRA_OWNER := $(shell od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
export E2E_RUN_ID E2E_ARTIFACTS E2E_KUBECONFIG E2E_CLUSTER_NAME CONTAINER_TOOL
export MARIN3R_E2E_BASELINE_CATALOG

.PHONY: e2e-raise-inotify e2e-restore-inotify
e2e-raise-inotify: ## Temporarily raise the host inotify limit, restoring with e2e-restore-inotify.
	./hack/e2e/inotify.sh raise "$(E2E_INOTIFY_STATE)"

e2e-restore-inotify: ## Restore the host inotify limit saved by e2e-raise-inotify.
	./hack/e2e/inotify.sh restore "$(E2E_INOTIFY_STATE)"

define run-e2e
	@trap 'status=$$?; trap - EXIT; ./hack/e2e/cluster.sh delete \
		--kind "$(KIND)" --name "$(E2E_CLUSTER_NAME)" \
		--registry-name "$(E2E_REGISTRY_NAME)" --artifacts "$(E2E_ARTIFACTS)" \
		--owner "$(E2E_INFRA_OWNER)" --container-tool "$(CONTAINER_TOOL)" || cleanup_status=$$?; \
		if [ "$(RAISE_INOTIFY)" = yes ]; then \
			$(MAKE) --no-print-directory e2e-restore-inotify \
				E2E_INOTIFY_STATE="$(E2E_ARTIFACTS)/inotify-state" || cleanup_status=$$?; \
		fi; \
		if [ "$$status" -eq 0 ]; then status=$${cleanup_status:-0}; fi; exit $$status' EXIT; \
	trap 'exit 130' INT; trap 'exit 143' TERM; \
	if [ "$(RAISE_INOTIFY)" = yes ]; then \
		$(MAKE) --no-print-directory e2e-raise-inotify \
			E2E_INOTIFY_STATE="$(E2E_ARTIFACTS)/inotify-state"; \
	fi; \
	./hack/e2e/cluster.sh create \
		--kind "$(KIND)" --name "$(E2E_CLUSTER_NAME)" \
		--kubeconfig "$(E2E_KUBECONFIG)" --artifacts "$(E2E_ARTIFACTS)" --owner "$(E2E_INFRA_OWNER)" \
		--node-image "kindest/node:$(KIND_K8S_VERSION)" \
		--registry-name "$(E2E_REGISTRY_NAME)" \
		--container-tool "$(CONTAINER_TOOL)" $(E2E_OLM_FLAGS); \
	$(GINKGO) $(filter-out -p,$(GINKGO_FLAGS)) -procs=$(E2E_PARALLELISM) \
		--json-report="$(E2E_ARTIFACTS)/ginkgo.json" \
		--junit-report="$(E2E_ARTIFACTS)/junit.xml" $(E2E_SUITE)
endef

.PHONY: e2e-test e2e-olm-selected e2e-olm-upgrade
e2e-test e2e-olm-selected e2e-olm-upgrade: export KUBECONFIG = $(E2E_KUBECONFIG)
e2e-test e2e-olm-selected e2e-olm-upgrade: go.work kind ginkgo kustomize controller-gen
e2e-test: export E2E_MODE = kustomize
e2e-test: E2E_SUITE = ./test/e2e/marin3r/...
e2e-test: ## Run the Kustomize-installed functional e2e lane.
	$(run-e2e)

e2e-olm-selected e2e-olm-upgrade: operator-sdk opm
e2e-olm-selected e2e-olm-upgrade: E2E_OLM_FLAGS = --olm --operator-sdk "$(abspath $(OPERATOR_SDK))"
e2e-olm-selected: export E2E_MODE = olm-selected
e2e-olm-selected: E2E_SUITE = ./test/e2e/marin3r/...
e2e-olm-selected: ## Run the OLM selected-namespace functional e2e lane.
	$(run-e2e)

e2e-olm-upgrade: export E2E_MODE = olm-upgrade
e2e-olm-upgrade: grpcurl
e2e-olm-upgrade: override E2E_PARALLELISM = 1
e2e-olm-upgrade: E2E_SUITE = ./test/e2e/upgrade/...
e2e-olm-upgrade: ## Run the serial stable-to-current OLM upgrade e2e lane.
	$(run-e2e)

##@ Build

.PHONY: build
build: manifests generate fmt vet vendor ## Build manager binary.
	go build -o bin/manager cmd/main.go

.PHONY: run
run: manifests generate fmt vet ## Run a controller from your host.
	go run ./cmd/main.go operator

# MULTI-PLATFORM BUILD/PUSH FUNCTIONS
# NOTE IF USING DOCKER (https://docs.docker.com/build/building/multi-platform/#prerequisites):
#   The "classic" image store of the Docker Engine does not support multi-platform images. 
#   Switching to the containerd image store ensures that your Docker Engine can push, pull,
#   and build multi-platform images.

# container-build-multiplatform will build a multiarch image using the defined container tool
# $1 - image tag
# $2 - container tool: docker/podman
# $3 - dockerfile path
# $4 - build context path
# $5 - platforms
define container-build-multiplatform
@{\
set -e; \
echo "Building $1 for $5 using $2"; \
if [ "$2" = "docker" ]; then \
	docker buildx build --platform $5 -f $3 --tag $1 $4; \
elif [ "$2" = "podman" ]; then \
	podman build --platform $5 -f $3 --manifest $1 $4; \
else \
	echo "unknown container tool $2"; exit -1; \
fi \
}
endef

# container-push-multiplatform will push a multiarch image using the defined container tool
# $1 - image tag
# $2 - container tool: docker/podman
define container-push-multiplatform
@{\
set -e; \
echo "Pushing $1 using $2"; \
if [ "$2" = "docker" ]; then \
	docker push $1; \
elif [ "$2" = "podman" ]; then \
	podman manifest push --all $1; \
else \
	echo "unknown container tool $2"; exit -1; \
fi \
}
endef

# LOCAL PLATFORM BUILD

.PHONY: container-build
container-build: manifests generate fmt vet vendor ## local platfrom build
	$(CONTAINER_TOOL) build -t $(IMG) .
	$(CONTAINER_TOOL) tag $(IMG) $(IMAGE_TAG_BASE):test

.PHONY: container-push
container-push:
	$(call container-push-multiplatform,$(IMG),$(CONTAINER_TOOL))

# MULTIPLATFORM BUILD

# PLATFORMS defines the target platforms for mult-platform build.
PLATFORMS ?= linux/arm64,linux/amd64

.PHONY: container-buildx
container-buildx: manifests generate fmt vet vendor ## cross-platfrom build
	$(call container-build-multiplatform,$(IMG),$(CONTAINER_TOOL),Dockerfile,.,$(PLATFORMS))
	
.PHONY: container-pushx
container-pushx:
	$(call container-push-multiplatform,$(IMG),$(CONTAINER_TOOL))

##@ Deployment

ifndef ignore-not-found
  ignore-not-found = false
endif

.PHONY: install
install: manifests kustomize ## Install CRDs into the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build config/crd | $(KUBECTL) apply -f -

.PHONY: uninstall
uninstall: manifests kustomize ## Uninstall CRDs from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build config/crd | $(KUBECTL) delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: deploy
deploy: manifests kustomize ## Deploy controller to the K8s cluster specified in ~/.kube/config.
	cd config/manager && $(KUSTOMIZE) edit set image controller=${IMG}
	cd config/webhook && $(KUSTOMIZE) edit set image controller=${IMG}
	$(KUSTOMIZE) build config/default | $(KUBECTL) apply -f -

.PHONY: undeploy
undeploy: kustomize ## Undeploy controller from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build config/default | $(KUBECTL) delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: deploy-test
deploy-test: manifests kustomize ## Deploy controller (test configuration) to the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build config/test | $(KUBECTL) apply -f -

.PHONY: undeploy-test
undeploy-test: manifests kustomize ## Undeploy controller (test configuration) from the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build config/test | $(KUBECTL) delete -f -

.PHONY: deploy-cert-manager
deploy-cert-manager: ## Deployes cert-manager in the K8s cluster specified in ~/.kube/config.
	$(KUBECTL) apply -f https://github.com/jetstack/cert-manager/releases/download/v1.17.2/cert-manager.yaml
	$(KUBECTL) -n cert-manager wait --timeout=300s --for=condition=Available deployments --all

##@ Dependencies

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p $(LOCALBIN)

## Tool Binaries
KUBECTL ?= kubectl
KUSTOMIZE ?= $(LOCALBIN)/kustomize
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest
GINKGO ?= $(LOCALBIN)/ginkgo
GRPCURL ?= $(LOCALBIN)/grpcurl
CRD_REFDOCS ?= $(LOCALBIN)/crd-ref-docs
KIND ?= $(LOCALBIN)/kind
GOLANGCI_LINT = $(LOCALBIN)/golangci-lint

## Tool Versions
KUSTOMIZE_VERSION ?= v5.6.0
CONTROLLER_TOOLS_VERSION ?= v0.18.0
#ENVTEST_VERSION is the version of controller-runtime release branch to fetch the envtest setup script (i.e. release-0.20)
ENVTEST_VERSION ?= $(shell go list -m -f "{{ .Version }}" sigs.k8s.io/controller-runtime | awk -F'[v.]' '{printf "release-%d.%d", $$2, $$3}')
#ENVTEST_K8S_VERSION is the version of Kubernetes to use for setting up ENVTEST binaries (i.e. 1.31)
ENVTEST_K8S_VERSION ?= $(shell go list -m -f "{{ .Version }}" k8s.io/api | awk -F'[v.]' '{printf "1.%d", $$3}')
GOLANGCI_LINT_VERSION ?= v2.15.0
GINKGO_VERSION ?= $(shell go list -m -f "{{ .Version }}" github.com/onsi/ginkgo/v2)
GRPCURL_VERSION ?= v1.9.3
CRD_REFDOCS_VERSION ?= v0.3.0
KIND_VERSION ?= v0.27.0

.PHONY: kustomize
kustomize: $(KUSTOMIZE) ## Download kustomize locally if necessary.
$(KUSTOMIZE): $(LOCALBIN)
	$(call go-install-tool,$(KUSTOMIZE),sigs.k8s.io/kustomize/kustomize/v5,$(KUSTOMIZE_VERSION))

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: setup-envtest
setup-envtest: envtest ## Download the binaries required for ENVTEST in the local bin directory.
	@echo "Setting up envtest binaries for Kubernetes version $(ENVTEST_K8S_VERSION)..."
	@$(ENVTEST) use $(ENVTEST_K8S_VERSION) --bin-dir $(LOCALBIN) -p path || { \
		echo "Error: Failed to set up envtest binaries for version $(ENVTEST_K8S_VERSION)."; \
		exit 1; \
	}

.PHONY: envtest
envtest: $(ENVTEST) ## Download setup-envtest locally if necessary.
$(ENVTEST): $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: ginkgo
ginkgo: $(GINKGO) ## Download ginkgo locally if necessary
$(GINKGO):
	$(call go-install-tool,$(GINKGO),github.com/onsi/ginkgo/v2/ginkgo,$(GINKGO_VERSION))

.PHONY: grpcurl
grpcurl: $(GRPCURL) ## Download grpcurl locally if necessary.
$(GRPCURL): $(LOCALBIN)
	$(call go-install-tool,$(GRPCURL),github.com/fullstorydev/grpcurl/cmd/grpcurl,$(GRPCURL_VERSION))

.PHONY: crd-ref-docs
crd-ref-docs: ## Download crd-ref-docs locally if necessary
	$(call go-install-tool,$(CRD_REFDOCS),github.com/elastic/crd-ref-docs,$(CRD_REFDOCS_VERSION))

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Download golangci-lint locally if necessary.
$(GOLANGCI_LINT): $(LOCALBIN)
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))

.PHONY: kind
kind: $(KIND) ## Download kind locally if necessary
$(KIND):
	$(call go-install-tool,$(KIND),sigs.k8s.io/kind,$(KIND_VERSION))

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f $(1) || true ;\
GOBIN=$(LOCALBIN) go install $${package} ;\
mv $(1) $(1)-$(3) ;\
} ;\
ln -sf $(1)-$(3) $(1)
endef

##@ Operator SDK related targets

.PHONY: operator-sdk
OPERATOR_SDK = bin/operator-sdk-$(OPERATOR_SDK_RELEASE)
OPERATOR_SDK_RELEASE = v1.42.3
operator-sdk: $(OPERATOR_SDK) ## Download the pinned operator-sdk locally if necessary.
$(OPERATOR_SDK):
	mkdir -p $(dir $(OPERATOR_SDK))
	OS=$(shell go env GOOS) ARCH=$(shell go env GOARCH); \
		curl -fsSLo "$(OPERATOR_SDK)" "https://github.com/operator-framework/operator-sdk/releases/download/$(OPERATOR_SDK_RELEASE)/operator-sdk_$${OS}_$${ARCH}"
	chmod +x "$(OPERATOR_SDK)"

.PHONY: bundle
bundle: manifests kustomize operator-sdk ## Generate bundle manifests and metadata, then validate generated files.
	$(OPERATOR_SDK) generate kustomize manifests -q
	cd config/manager && $(KUSTOMIZE) edit set image controller=$(IMG)
	cd config/webhook && $(KUSTOMIZE) edit set image controller=${IMG}
	$(KUSTOMIZE) build config/manifests | $(OPERATOR_SDK) generate bundle $(BUNDLE_GEN_FLAGS)

.PHONY: bundle-build
bundle-build: ## Build the bundle image.
	$(CONTAINER_TOOL) build -f bundle.Dockerfile -t $(BUNDLE_IMG) .

.PHONY: bundle-push
bundle-push: ## Push the bundle image.
	$(CONTAINER_TOOL) push $(BUNDLE_IMG)

.PHONY: bundle-validate ## Validate the bundle. Bundle needs to be pushed to the registry beforehand.
bundle-validate: operator-sdk
	$(OPERATOR_SDK) bundle validate ./bundle --select-optional name=multiarch

.PHONY: opm
OPM = $(LOCALBIN)/opm-$(OPM_RELEASE)
OPM_RELEASE = v1.23.0
opm: $(OPM) ## Download the pinned opm locally if necessary.
$(OPM):
	mkdir -p $(dir $(OPM))
	OS=$(shell go env GOOS) ARCH=$(shell go env GOARCH); \
		curl -fsSLo "$(OPM)" "https://github.com/operator-framework/operator-registry/releases/download/$(OPM_RELEASE)/$${OS}-$${ARCH}-opm"
	chmod +x "$(OPM)"

# A comma-separated list of bundle images (e.g. make catalog-build BUNDLE_IMGS=example.com/operator-bundle:v0.1.0,example.com/operator-bundle:v0.2.0).
# These images MUST exist in a registry and be pull-able.
BUNDLE_IMGS ?= $(BUNDLE_IMG)

##@ Catalog

# The image tag given to the resulting catalog image (e.g. make catalog-build CATALOG_IMG=example.com/operator-catalog:v0.2.0).
CATALOG_IMG ?= $(IMAGE_TAG_BASE)-catalog:v$(VERSION)

# The image contailer file for the catalog
CATALOG_CONTAINER_FILE := "catalog.Dockerfile"

# The image docker context for the catalog
CATALOG_CONTAINER_CTX := "catalog/"

# Default catalog base image to append bundles to
CATALOG_BASE_IMG ?= $(IMAGE_TAG_BASE)-catalog:latest

# Default catalog channel file
CATALOG_CHANNEL_FILE ?= catalog/marin3r/stable-channel.yaml

# Catalog CSVs path
CATALOG_OBJECTS_PATH := catalog/marin3r/objects/marin3r.v$(VERSION).clusterserviceversion.yaml

# Set CATALOG_BASE_IMG to an existing catalog image tag to add $BUNDLE_IMGS to that image.
ifneq ($(origin CATALOG_BASE_IMG), undefined)
FROM_INDEX_OPT := --from-index $(CATALOG_BASE_IMG)
endif

.PHONY: catalog
catalog: catalog-add-bundle catalog-validate  ## Update and validate the catalog with the current bundle.

$(CATALOG_OBJECTS_PATH): opm # Render the current clusterserviceversion yaml from the bundle container into the catalog.
	$(OPM) render $(BUNDLE_IMGS) -oyaml > $(CATALOG_OBJECTS_PATH)

.PHONY: catalog-add-entry
catalog-add-entry: # Adds a catalog entry if missing
	@if ! grep -Eq 'name: marin3r\.v$(VERSION)$$' $(CATALOG_CHANNEL_FILE); then \
		prev=$$(yq '.entries[-1].name' $(CATALOG_CHANNEL_FILE)); \
		prev_version=$${prev#marin3r.v}; \
		NAME="marin3r.v$(VERSION)" PREV="$$prev" \
			yq -i '.entries += [{"name": strenv(NAME), "replaces": strenv(PREV)}]' $(CATALOG_CHANNEL_FILE); \
		if ! echo '$(VERSION)' | grep -q alpha; then \
			RANGE=">=$$prev_version <$(VERSION)" \
				yq -i '.entries[-1].skipRange = strenv(RANGE)' $(CATALOG_CHANNEL_FILE); \
		fi; \
	fi

.PHONY: catalog-add-bundle-to-alpha
catalog-add-bundle-to-alpha: override CATALOG_CHANNEL_FILE=catalog/marin3r/alpha-channel.yaml
catalog-add-bundle-to-alpha: $(CATALOG_OBJECTS_PATH) catalog-add-entry # Adds the alpha bundle to a file based catalog

.PHONY: catalog-add-bundle-to-stable
catalog-add-bundle-to-stable: $(CATALOG_OBJECTS_PATH) catalog-add-bundle-to-alpha # Adds a bundle to a file based catalog
	$(MAKE) catalog-add-entry

.PHONY: catalog-add-bundle
catalog-add-bundle: $(CATALOG_OBJECTS_PATH) # Adds a bundle to a file based catalog
	if echo $(VERSION) | grep -q 'alpha'; \
		then $(MAKE) catalog-add-bundle-to-alpha; \
		else $(MAKE) catalog-add-bundle-to-stable; \
	fi

.PHONY: catalog-validate
catalog-validate: opm ## Validate the file based catalog.
	$(OPM) validate catalog/marin3r

.PHONY: catalog-build
catalog-build: catalog-validate ## Build the file based catalog image.
	$(call container-build-multiplatform,$(CATALOG_IMG),$(CONTAINER_TOOL),$(CATALOG_CONTAINER_FILE),$(CATALOG_CONTAINER_CTX),$(PLATFORMS))

.PHONY: catalog-run
catalog-run: catalog-build ## Run the catalog image locally.
	$(CONTAINER_TOOL) run --rm -p 50051:50051 $(CATALOG_IMG)

# Push the catalog image.
.PHONY: catalog-push
catalog-push: ## Push a catalog image.
	$(call container-push-multiplatform,$(CATALOG_IMG),$(CONTAINER_TOOL))

##@ Kind Deployment

export KIND_K8S_VERSION ?= v1.32.2
KIND_CLUSTER_NAME ?= marin3r
KIND_KUBECONFIG ?= $(CURDIR)/kubeconfig
ifeq ($(CONTAINER_TOOL),podman)
export KIND_EXPERIMENTAL_PROVIDER=podman
endif

.PHONY: kind-create
kind-create: export KUBECONFIG = $(KIND_KUBECONFIG)
kind-create: container-build kind ## Create the stable developer cluster and load the test image.
	$(KIND) create cluster \
		--name $(KIND_CLUSTER_NAME) \
		--kubeconfig $(KIND_KUBECONFIG) \
		--wait 5m \
		--config test/kind.yaml \
		--image kindest/node:$(KIND_K8S_VERSION)
	$(MAKE) deploy-cert-manager
	$(MAKE) kind-load-image

.PHONY: kind-deploy
kind-deploy: export KUBECONFIG = $(KIND_KUBECONFIG)
kind-deploy: manifests kustomize ## Deploy operator to the Kind K8s cluster.
	$(KUSTOMIZE) build config/test | $(KUBECTL) apply -f -

.PHONY: kind-undeploy
kind-undeploy: export KUBECONFIG = $(KIND_KUBECONFIG)
kind-undeploy: ## Undeploy controller from the Kind K8s cluster.
	$(KUSTOMIZE) build config/test | $(KUBECTL) delete -f -

.PHONY: kind-load-image
kind-load-image: export KUBECONFIG = $(KIND_KUBECONFIG)
kind-load-image: kind ## Load the existing test image into the developer cluster.
	@tmpfile=$$(mktemp); trap 'rm -f "$$tmpfile"' EXIT; \
		$(CONTAINER_TOOL) save -o "$${tmpfile}" $(IMAGE_TAG_BASE):test; \
		$(KIND) load image-archive "$${tmpfile}" --name $(KIND_CLUSTER_NAME)

.PHONY: kind-refresh-image
kind-refresh-image: export KUBECONFIG = $(KIND_KUBECONFIG)
kind-refresh-image: manifests kind container-build ## Reload the image and delete the old pods.
	$(MAKE) kind-load-image
	$(KUBECTL) -n marin3r-system delete pod -l control-plane=controller-manager
	$(KUBECTL) -n marin3r-system delete pod -l control-plane=controller-webhook
	$(KUBECTL) -n default delete pod -l app.kubernetes.io/component=discovery-service

.PHONY: kind-delete
kind-delete: kind ## Delete the stable developer kind cluster.
	$(KIND) delete cluster --name $(KIND_CLUSTER_NAME)

##@ Release

.PHONY: prepare-alpha-release
prepare-alpha-release: bump-release generate fmt vet manifests go-generate vendor bundle ## Generates bundle manifests for alpha channel release
	$(MAKE) bundle CHANNELS=alpha DEFAULT_CHANNEL=alpha

.PHONY: prepare-stable-release
prepare-stable-release: bump-release generate fmt vet manifests go-generate vendor bundle refdocs ## Generates bundle manifests for stable channel release
	$(MAKE) bundle CHANNELS=alpha,stable DEFAULT_CHANNEL=stable

.PHONY: bump-release
bump-release: ## Write the release name to the Makefile; go-generate embeds it in the version package
	sed -i 's/^VERSION ?= .*/VERSION ?= $(VERSION)/' Makefile

# The shared publisher owns ordering, immutable publication and recovery.
CHANNEL ?= alpha

.PHONY: release-prepare
release-prepare: ## Prepare and verify the explicitly reserved release version.
	$(MAKE) verify-generated
	$(MAKE) prepare-$(CHANNEL)-release
	@grep -Fxq 'VERSION ?= $(VERSION)' Makefile
	@grep -Fq 'version string = "v$(VERSION)"' api/pkg/version/zz_generated.go

.PHONY: release-check
release-check: ## Run checks before exposing release artifacts.
	$(MAKE) test TEST_GH_ACTIONS_OUTPUT=true
	$(MAKE) e2e-test TEST_GH_ACTIONS_OUTPUT=true IMG=$(IMAGE_TAG_BASE):test

.PHONY: release-operator-build release-operator-push
release-operator-build: container-buildx
release-operator-push: container-pushx

.PHONY: release-bundle
release-bundle: ## Regenerate the bundle with the supplied immutable operator IMG.
	@if [ "$(CHANNEL)" = stable ]; then \
		$(MAKE) bundle CHANNELS=alpha,stable DEFAULT_CHANNEL=stable; \
	else \
		$(MAKE) bundle CHANNELS=alpha DEFAULT_CHANNEL=alpha; \
	fi

.PHONY: release-bundle-build release-bundle-push release-bundle-validate
release-bundle-build: bundle-build
release-bundle-push: bundle-push
release-bundle-validate: bundle-validate

.PHONY: release-catalog
release-catalog: ## Append the supplied immutable BUNDLE_IMGS to the restored catalog.
	$(MAKE) catalog-add-bundle-to-$(CHANNEL)
	$(MAKE) catalog-validate

.PHONY: release-catalog-build release-catalog-push
release-catalog-build: catalog-build
release-catalog-push: catalog-push

##@ Run components locally

$(TMP)/certs:
	hack/gen-certs.sh

ENVOY_VERSION ?= v1.23.2

.PHONY: run-ds
run-ds: ## locally starts a discovery service
run-ds: manifests generate fmt vet go-generate $(TMP)/certs
	WATCH_NAMESPACE="default" go run cmd/main.go \
		discovery-service \
		--server-certificate-path $(TMP)/certs/server \
		--ca-certificate-path $(TMP)/certs/ca \
		--client-certificate-path $(TMP)/certs/client \
		--metrics-bind-address :8383 \
		--debug

run-envoy: ## runs an envoy process in a container that will try to connect to a local discovery service
run-envoy: $(TMP)/certs
	docker run -ti --rm \
		--network=host \
		--add-host marin3r.default.svc:127.0.0.1 \
		-v $(shell pwd)/$(TMP)/certs/client:/etc/envoy/tls \
		-v $(shell pwd)/examples/local:/config \
		docker.io/envoyproxy/envoy:$(ENVOY_VERSION) \
		envoy -c /config/envoy-client-bootstrap.yaml $(ARGS)

##@ Other

.PHONY: refdocs
refdocs: ## Generates api reference documentation from code
refdocs: crd-ref-docs
	$(CRD_REFDOCS) \
		--source-path=api \
		--config=docs/api-reference/config.yaml \
		--renderer=asciidoctor \
		--output-path=docs/api-reference/reference.asciidoc

$(TMP): ## Create project local tmp directory
	mkdir tmp

.PHONY: clean
clean: ## Clean project directory
	rm -rf $(TMP) $(LOCALBIN) $(COVERPROFILE) kubeconfig
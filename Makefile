GOOS      := linux
GOARCH    := arm64
BUILD     := build
FUNCTIONS := $(notdir $(wildcard cmd/*))
ZIPS      := $(addprefix $(BUILD)/,$(addsuffix .zip,$(FUNCTIONS)))

.PHONY: all clean build zips test lint fmt vet asl-check tf-fmt tf-validate changelog version run-local invoke-local

test:
	go test -race -shuffle=on -count=1 ./...

lint:
	golangci-lint run ./...

fmt:
	golangci-lint fmt ./...

vet:
	go vet ./...

asl-check:
	go test -count=1 ./internal/asl/...

tf-fmt:
	terraform -chdir=terraform fmt -check -recursive

tf-validate: zips
	terraform -chdir=terraform init -backend=false -input=false >/dev/null
	terraform -chdir=terraform validate

COMMON_SRCS := $(shell find ./internal -name '*.go' -not -name '*_test.go') go.mod go.sum

all: zips

zips: $(ZIPS)

build: $(addprefix $(BUILD)/,$(addsuffix /bootstrap,$(FUNCTIONS)))

$(BUILD)/%.zip: $(BUILD)/%/bootstrap
	cd $(BUILD)/$* && rm -f ../$*.zip && zip -q ../$*.zip bootstrap

.SECONDEXPANSION:
$(BUILD)/%/bootstrap: $$(wildcard cmd/%/*.go) $(COMMON_SRCS)
	mkdir -p $(BUILD)/$*
	GOOS=$(GOOS) GOARCH=$(GOARCH) CGO_ENABLED=0 go build -tags lambda.norpc -ldflags="-s -w" -o $@ ./cmd/$*

LOCAL      := $(BUILD)/local
LOCAL_PORT ?= 9000
CMD        ?= api
EVENT      ?= events/api-start-order.json
RIE_IMAGE  := public.ecr.aws/lambda/provided:al2023
LOCAL_ARCH := $(shell uname -m)
ifeq ($(LOCAL_ARCH),x86_64)
  LOCAL_GOARCH := amd64
else
  LOCAL_GOARCH := arm64
endif

$(LOCAL)/$(CMD)/bootstrap: $(wildcard cmd/$(CMD)/*.go) $(COMMON_SRCS)
	mkdir -p $(LOCAL)/$(CMD)
	GOOS=linux GOARCH=$(LOCAL_GOARCH) CGO_ENABLED=0 go build -tags lambda.norpc -o $@ ./cmd/$(CMD)

run-local: $(LOCAL)/$(CMD)/bootstrap
	docker run --rm -p $(LOCAL_PORT):8080 \
		$(if $(wildcard .env.local),--env-file .env.local,) \
		-v "$(CURDIR)/$(LOCAL)/$(CMD)":/var/task \
		--entrypoint /usr/local/bin/aws-lambda-rie \
		$(RIE_IMAGE) /var/task/bootstrap

invoke-local:
	curl -s http://localhost:$(LOCAL_PORT)/2015-03-31/functions/function/invocations \
		-d @$(EVENT) | (jq . 2>/dev/null || cat)

clean:
	rm -rf $(BUILD)

changelog:
	git-cliff -o CHANGELOG.md

version:
	@git-cliff --bumped-version 2>/dev/null || echo "0.1.0"

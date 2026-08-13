# Makefile for the Go 1.27 benchmark companion repository.
#
# Every target pins its toolchain explicitly and sets GOTOOLCHAIN=local, so a
# mismatch between a go.mod `go` directive and the toolchain fails loudly
# instead of silently downloading a different Go and reporting numbers from it.
#
# See ENVIRONMENT.md for the machine these were run on.

GO127 := go1.27rc1
GO126 := go1.26.5

export GOTOOLCHAIN := local

# benchstat needs several samples per side to say anything useful. Ten is the
# usual floor; raise it for a quieter result at the cost of wall clock.
BENCHCOUNT ?= 10
BENCHTIME  ?= 1s

RESULTS := results
BENCHSTAT := benchstat

# Run benchmarks with the test binary only, never the tests themselves.
BENCHFLAGS := -run='^$$' -bench=. -benchmem -benchtime=$(BENCHTIME)

.PHONY: all test bench bench-json bench-alloc results clean tools env

all: test

## tools: install benchstat, used by every cross-version comparison.
tools:
	$(GO127) install golang.org/x/perf/cmd/benchstat@latest

## env: print the toolchains in use, so a results file can be traced back.
env:
	@$(GO127) version
	@$(GO126) version

## test: run every test in the module under go1.27rc1.
test:
	$(GO127) test ./...

## bench: run every benchmark in the root module under go1.27rc1.
bench:
	$(GO127) test $(BENCHFLAGS) ./...

# ---------------------------------------------------------------------------
# Cross-version comparisons
#
# Runs alternate between the two toolchains rather than running all of one and
# then all of the other. On a laptop, sustained benchmarking heats the chassis
# and the later runs throttle; running them back to back would load that drift
# entirely onto whichever toolchain ran second and show up as a fake
# regression. Alternating spreads it across both sides.
# ---------------------------------------------------------------------------

## bench-json: encoding/json marshal and unmarshal, 1.26 against rc1.
bench-json: | $(RESULTS)
	@rm -f $(RESULTS)/02-json-v2-126.txt $(RESULTS)/02-json-v2-127.txt
	@for i in $$(seq 1 $(BENCHCOUNT)); do \
		echo "  json sample $$i/$(BENCHCOUNT)"; \
		(cd 02-json-v2/compare && $(GO126) test $(BENCHFLAGS) -count=1 ./...) \
			>> $(RESULTS)/02-json-v2-126.txt 2>&1; \
		(cd 02-json-v2/compare && $(GO127) test $(BENCHFLAGS) -count=1 ./...) \
			>> $(RESULTS)/02-json-v2-127.txt 2>&1; \
	done
	@$(BENCHSTAT) \
		go1.26.5=$(RESULTS)/02-json-v2-126.txt \
		go1.27rc1=$(RESULTS)/02-json-v2-127.txt \
		| tee $(RESULTS)/02-json-v2-benchstat.txt

## bench-alloc: allocation size sweep, 1.26 against rc1, plus the experiment off.
bench-alloc: | $(RESULTS)
	@rm -f $(RESULTS)/04-allocation-126.txt \
	       $(RESULTS)/04-allocation-127.txt \
	       $(RESULTS)/04-allocation-127-nossm.txt
	@for i in $$(seq 1 $(BENCHCOUNT)); do \
		echo "  alloc sample $$i/$(BENCHCOUNT)"; \
		(cd 04-allocation/compare && $(GO126) test $(BENCHFLAGS) -count=1 ./...) \
			>> $(RESULTS)/04-allocation-126.txt 2>&1; \
		(cd 04-allocation/compare && $(GO127) test $(BENCHFLAGS) -count=1 ./...) \
			>> $(RESULTS)/04-allocation-127.txt 2>&1; \
		(cd 04-allocation/compare && GOEXPERIMENT=nosizespecializedmalloc \
			$(GO127) test $(BENCHFLAGS) -count=1 ./...) \
			>> $(RESULTS)/04-allocation-127-nossm.txt 2>&1; \
	done
	@$(BENCHSTAT) \
		go1.26.5=$(RESULTS)/04-allocation-126.txt \
		go1.27rc1=$(RESULTS)/04-allocation-127.txt \
		go1.27rc1-nossm=$(RESULTS)/04-allocation-127-nossm.txt \
		| tee $(RESULTS)/04-allocation-benchstat.txt

$(RESULTS):
	mkdir -p $(RESULTS)

## results: run everything and write one file per topic into results/.
##
## Run this with the machine otherwise idle. Concurrent work invalidates every
## timing number in here.
results: | $(RESULTS)
	@echo "==> environment"
	@{ $(GO127) version; $(GO126) version; date -u; } > $(RESULTS)/00-environment.txt
	@echo "==> 01-generic-methods"
	-@$(GO127) test -v ./01-generic-methods/... > $(RESULTS)/01-generic-methods.txt 2>&1
	@echo "==> 02-json-v2"
	-@$(GO127) test -v ./02-json-v2/... > $(RESULTS)/02-json-v2.txt 2>&1
	@$(MAKE) bench-json
	@echo "==> 03-goroutine-leak"
	-@$(GO127) test -v ./03-goroutine-leak/... > $(RESULTS)/03-goroutine-leak.txt 2>&1
	@echo "==> 04-allocation"
	-@$(GO127) test -v ./04-allocation/... > $(RESULTS)/04-allocation.txt 2>&1
	@$(MAKE) bench-alloc
	@echo "==> 05-mldsa"
	-@$(GO127) test -v ./05-mldsa/... > $(RESULTS)/05-mldsa.txt 2>&1
	@echo "==> 06-net-http"
	-@$(GO127) test -v ./06-net-http/... > $(RESULTS)/06-net-http.txt 2>&1
	@echo "==> 07-testing-toolchain"
	-@$(GO127) test -v ./07-testing-toolchain/... > $(RESULTS)/07-testing-toolchain.txt 2>&1
	@echo
	@echo "results written to $(RESULTS)/"
	@ls -la $(RESULTS)/

## clean: remove built binaries and generated artefacts, but never results/.
clean:
	$(GO127) clean ./...
	rm -f *.test *.prof
	find . -name '*.test' -delete

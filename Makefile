# Scylla Makefile (minimal & direct)
# Examples:
#   make build
#   make test
#   make sprt CAND=nets/new.nnue
#   make gauntlet [GEN=N]
#   make rr [GEN=N]
#   make cloud ARCH=v3 POS=50M
#   make cloud ARCH=v2 POS=10M DRY_RUN=1

ENGINE      ?= ./bin/scylla
DATAGEN_BIN ?= ./bin/datagen
ARENA_BIN   ?= ./bin/arena
PYTHON      ?= trainer/.venv/bin/python
BOOK        ?= books/openings.epd
CHAMP       ?= nets/champion.nnue
CAND        ?= nets/candidate.nnue
CHAMP_PT    ?= nets/champion.pt
CAND_PT     ?= nets/candidate.pt

# Architecture selector: v1 | v2 | v3 (default)
ARCH        ?= v3
POS         ?= 50M
TC          ?= 10+0.1
ROUNDS      ?= 50
CONC        ?= 4
ORDO_SIMS   ?= 100
GAMES       ?= 10000
NODES       ?= 5000
EPOCHS      ?= 15
GEN         ?=
DRY_RUN     ?=

GEN_FLAG    := $(if $(GEN),-gen $(GEN),)
GEN_PAD     := $(shell printf '%04d' $(if $(GEN),$(GEN),1))
DRY_FLAG    := $(if $(filter 1 true yes,$(DRY_RUN)),--dry-run,)

.PHONY: help build test sprt gauntlet rr datagen train cloud vm-status vm-cleanup

help:
	@echo "Scylla Makefile:"
	@echo "  make build                 Build scylla, datagen, arena"
	@echo "  make test                  Run go test -race ./..."
	@echo "  make sprt [CAND=...]       Run local SPRT gate"
	@echo "  make gauntlet [GEN=N]      Run local Ordo gauntlet"
	@echo "  make rr [GEN=N]            Run local Ordo round-robin"
	@echo "  make datagen [GEN=N]       Generate local self-play shard"
	@echo "  make train [GEN=N]         Train local NNUE from shard"
	@echo "  make cloud [ARCH=v3] [POS=50M] [DRY_RUN=1]"
	@echo "                             Run full GCP pipeline (auto max VMs -> T4 -> test VM)"
	@echo "  make vm-status             Check running GCP VMs, disks, and GCS"
	@echo "  make vm-cleanup            Force delete GPU VM and stop CPU VM"

build:
	go build -o $(ENGINE) ./cmd/scylla
	go build -o $(DATAGEN_BIN) ./cmd/datagen
	go build -o $(ARENA_BIN) ./cmd/arena

test:
	go test -race ./...

sprt:
	$(ARENA_BIN) sprt -engine $(ENGINE) -candidate $(CAND) -champion $(CHAMP) \
		-book $(BOOK) -tc $(TC) -concurrency $(CONC) $(GEN_FLAG)

gauntlet:
	$(ARENA_BIN) gauntlet -engine $(ENGINE) -nnue $(CHAMP) -book $(BOOK) \
		-mode gauntlet -tc $(TC) -rounds $(ROUNDS) -concurrency $(CONC) \
		-ordo-sims $(ORDO_SIMS) $(GEN_FLAG)

rr:
	$(ARENA_BIN) gauntlet -engine $(ENGINE) -nnue $(CHAMP) -book $(BOOK) \
		-mode round-robin -tc $(TC) -rounds $(ROUNDS) -concurrency $(CONC) \
		-ordo-sims $(ORDO_SIMS) $(GEN_FLAG)

datagen:
	mkdir -p data
	$(DATAGEN_BIN) --games $(GAMES) --nodes $(NODES) --book $(BOOK) \
		$(if $(wildcard $(CHAMP)),--nnue $(CHAMP),) --out data/gen_$(GEN_PAD).bin

train:
	$(PYTHON) trainer/train.py --data data/gen_$(GEN_PAD).bin \
		--out $(CAND) --checkpoint-out $(CAND_PT) \
		$(if $(wildcard $(CHAMP_PT)),--init-model $(CHAMP_PT),) --epochs $(EPOCHS)

cloud:
	./gcp/pipeline.sh --$(ARCH) --target-positions $(POS) $(DRY_FLAG)

vm-status:
	./gcp/monitor.sh

vm-cleanup:
	./gcp/delete-gpu.sh --force
	./gcp/stop-cpu.sh

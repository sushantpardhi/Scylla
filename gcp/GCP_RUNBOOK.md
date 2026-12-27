# Scylla GCP Runbook

- **Project ID:** `fleet-acumen-518509-c8`
- **Billing Account:** `01E939-BEBACD-C42626` (INR-denominated)
- **Trial Credit Expiry:** March 23, 2027
- **Cumulative Alert Budget:** `4e349da6-63d2-455b-9f56-82392f62fc6d` (`23,200 INR`, `exclude-all-credits`, `2026-12-22` → `2027-03-23`)
- **Primary Region:** `europe-west4` (Netherlands)
- **GCS Bucket:** `gs://scylla-datagen-fleet-acumen-518509-c8` (uniform access, 14-day `tmp/` lifecycle delete)
- **Service Account:** `scylla-worker@fleet-acumen-518509-c8.iam.gserviceaccount.com` (`roles/storage.objectAdmin` on bucket only)

## Budget Allocation ($300 Total)
- **CPU Spot (`c4a-highcpu-16`):** `$185` (~1,990 hrs in `europe-west4`)
- **GPU Spot (`n1-standard-4` + T4):** `$45` *(or rolled into CPU if quota stays `0`)*
- **Persistent Disks & GCS:** `$25`
- **Internet Egress:** `$25`
- **Safety Buffer:** `$20`

## GPU Quota Status & Fallback
`GPUS_ALL_REGIONS` is currently **`0`**. To request `1`:
1. Open **Cloud Console → IAM & Admin → Quotas & System Limits**
2. Filter `GPUS_ALL_REGIONS` → **Edit Quotas** → request `1`.

**Fallback (Free Colab T4 / Kaggle T4×2):**
- Generate `.bin` shards on `scylla-cpu-1` and sync to `gs://scylla-datagen-fleet-acumen-518509-c8/runs/...`.
- Download selected shards into Kaggle/Colab, train `.nnue`, and upload weights back to `weights/`.

## Common Commands
- Monitor VMs, disks, bucket size, preemptions: `./gcp/monitor.sh` (or `--watch 60`)
- Launch CPU VM: `./gcp/create-cpu.sh` (only when ready)
- Start / Stop CPU VM: `./gcp/start-cpu.sh` / `./gcp/stop-cpu.sh`
- Delete ephemeral GPU VM: `./gcp/delete-gpu.sh`
- Download weights/logs: `./gcp/sync-down.sh`
- Full teardown: `./gcp/cleanup-all.sh`

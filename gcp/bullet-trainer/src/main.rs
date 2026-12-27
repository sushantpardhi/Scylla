use bullet_lib::{
    game::{
        inputs::{Chess768, ChessBucketsMirrored},
        outputs::MaterialCount,
    },
    nn::optimiser::AdamW,
    trainer::{
        save::SavedFormat,
        schedule::{TrainingSchedule, TrainingSteps, lr, wdl},
        settings::LocalSettings,
    },
    value::{ValueTrainerBuilder, loader::DirectSequentialDataLoader},
};

// Matches internal/nnue/accumulator.go KingBucketTable8 (mirrored across files a-d).
const KING_BUCKET_LAYOUT_8: [usize; 32] = [
    0, 1, 2, 3,
    4, 4, 5, 5,
    6, 6, 6, 6,
    6, 6, 6, 6,
    7, 7, 7, 7,
    7, 7, 7, 7,
    7, 7, 7, 7,
    7, 7, 7, 7,
];

fn main() {
    let data_path = std::env::var("SCYLLA_BULLET_DATA")
        .unwrap_or_else(|_| "data/bullet-train.bin".to_string());
    let out_dir = std::env::var("SCYLLA_BULLET_OUT")
        .unwrap_or_else(|_| "checkpoints".to_string());
    let superbatches: usize = std::env::var("SCYLLA_SUPERBATCHES")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(20);
    let hidden_size: usize = std::env::var("SCYLLA_HIDDEN_SIZE")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(256);
    let output_buckets: usize = std::env::var("SCYLLA_OUTPUT_BUCKETS")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(8);
    let king_buckets: usize = std::env::var("SCYLLA_KING_BUCKETS")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(1);

    if hidden_size != 256 && hidden_size != 512 {
        panic!("SCYLLA_HIDDEN_SIZE must be 256 or 512, got {hidden_size}");
    }
    if output_buckets != 1 && output_buckets != 8 {
        panic!("SCYLLA_OUTPUT_BUCKETS must be 1 (v1) or 8 (v2/v3), got {output_buckets}");
    }
    if king_buckets != 1 && king_buckets != 8 {
        panic!("SCYLLA_KING_BUCKETS must be 1 or 8, got {king_buckets}");
    }

    let batch_size: usize = std::env::var("SCYLLA_BATCH_SIZE")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(16_384);
    let batches_per_sb: usize = std::env::var("SCYLLA_BATCHES_PER_SB")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(6104);
    let wdl_start: f32 = std::env::var("SCYLLA_WDL_START")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(0.25);
    let wdl_end: f32 = std::env::var("SCYLLA_WDL_END")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(wdl_start);
    let initial_lr: f32 = std::env::var("SCYLLA_INITIAL_LR")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(0.001);
    let final_lr: f32 = std::env::var("SCYLLA_FINAL_LR")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(0.0001);
    let save_rate: usize = std::env::var("SCYLLA_SAVE_RATE")
        .ok()
        .and_then(|s| s.parse().ok())
        .unwrap_or(5);
    let resume_from = std::env::var("SCYLLA_RESUME_FROM")
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty());
    let start_sb: usize = std::env::var("SCYLLA_START_SB")
        .ok()
        .and_then(|s| s.parse().ok())
        .filter(|&s| s >= 1)
        .unwrap_or(1);

    if start_sb > superbatches {
        panic!("SCYLLA_START_SB ({start_sb}) must be <= SCYLLA_SUPERBATCHES ({superbatches})");
    }

    let schedule = TrainingSchedule {
        net_id: "scylla-bullet".to_string(),
        eval_scale: 400.0,
        steps: TrainingSteps {
            batch_size,
            batches_per_superbatch: batches_per_sb,
            start_superbatch: start_sb,
            end_superbatch: superbatches,
        },
        wdl_scheduler: wdl::LinearWDL { start: wdl_start, end: wdl_end },
        lr_scheduler: lr::CosineDecayLR {
            initial_lr,
            final_lr,
            final_superbatch: superbatches,
        },
        save_rate,
    };

    let loader_threads: usize = std::env::var("SCYLLA_LOADER_THREADS")
        .ok()
        .and_then(|s| s.parse().ok())
        .filter(|&t| t >= 1)
        .unwrap_or(4);

    let settings = LocalSettings {
        threads: loader_threads,
        test_set: None,
        output_directory: &out_dir,
        batch_queue_size: 64,
    };

    let dataloader = DirectSequentialDataLoader::new(&[&data_path]);

    if king_buckets == 8 {
        // Scylla v3 architecture: (768x8 mirrored -> H)x2 -> 8 output buckets
        let input_size = 768 * 8;
        let mut trainer = ValueTrainerBuilder::default()
            .dual_perspective()
            .optimiser(AdamW)
            .inputs(ChessBucketsMirrored::new(KING_BUCKET_LAYOUT_8))
            .output_buckets(MaterialCount::<8>)
            .save_format(&[
                SavedFormat::id("l0w").quantise::<i16>(255),
                SavedFormat::id("l0b").quantise::<i16>(255),
                SavedFormat::id("l1w").quantise::<i16>(64),
                SavedFormat::id("l1b").quantise::<i32>(255 * 64),
            ])
            .loss_fn(|output, target| output.sigmoid().squared_error(target))
            .build(|builder, stm_inputs, ntm_inputs, output_buckets| {
                let l0 = builder.new_affine("l0", input_size, hidden_size);
                let l1 = builder.new_affine("l1", 2 * hidden_size, 8);

                let stm_hidden = l0.forward(stm_inputs).screlu();
                let ntm_hidden = l0.forward(ntm_inputs).screlu();
                let hidden = stm_hidden.concat(ntm_hidden);
                l1.forward(hidden).select(output_buckets)
            });
        if let Some(ref ckpt_path) = resume_from {
            println!("Resuming v3 from checkpoint: {ckpt_path} (start_superbatch={start_sb})");
            trainer.load_from_checkpoint(ckpt_path);
        }
        trainer.run(&schedule, &settings, &dataloader);
    } else if output_buckets == 8 {
        // Scylla v2 / v3 (no king buckets): (768 -> H)x2 -> 8 output buckets
        let mut trainer = ValueTrainerBuilder::default()
            .dual_perspective()
            .optimiser(AdamW)
            .inputs(Chess768)
            .output_buckets(MaterialCount::<8>)
            .save_format(&[
                SavedFormat::id("l0w").quantise::<i16>(255),
                SavedFormat::id("l0b").quantise::<i16>(255),
                SavedFormat::id("l1w").quantise::<i16>(64),
                SavedFormat::id("l1b").quantise::<i32>(255 * 64),
            ])
            .loss_fn(|output, target| output.sigmoid().squared_error(target))
            .build(|builder, stm_inputs, ntm_inputs, output_buckets| {
                let l0 = builder.new_affine("l0", 768, hidden_size);
                let l1 = builder.new_affine("l1", 2 * hidden_size, 8);

                let stm_hidden = l0.forward(stm_inputs).screlu();
                let ntm_hidden = l0.forward(ntm_inputs).screlu();
                let hidden = stm_hidden.concat(ntm_hidden);
                l1.forward(hidden).select(output_buckets)
            });
        if let Some(ref ckpt_path) = resume_from {
            println!("Resuming v2 from checkpoint: {ckpt_path} (start_superbatch={start_sb})");
            trainer.load_from_checkpoint(ckpt_path);
        }
        trainer.run(&schedule, &settings, &dataloader);
    } else {
        // Legacy Scylla v1 architecture: (768 -> 256)x2 -> 1
        let mut trainer = ValueTrainerBuilder::default()
            .dual_perspective()
            .optimiser(AdamW)
            .inputs(Chess768)
            .save_format(&[
                SavedFormat::id("l0w").quantise::<i16>(255),
                SavedFormat::id("l0b").quantise::<i16>(255),
                SavedFormat::id("l1w").quantise::<i16>(64),
                SavedFormat::id("l1b").quantise::<i32>(255 * 64),
            ])
            .loss_fn(|output, target| output.sigmoid().squared_error(target))
            .build(|builder, stm_inputs, ntm_inputs| {
                let l0 = builder.new_affine("l0", 768, hidden_size);
                let l1 = builder.new_affine("l1", 2 * hidden_size, 1);

                let stm_hidden = l0.forward(stm_inputs).screlu();
                let ntm_hidden = l0.forward(ntm_inputs).screlu();
                let hidden = stm_hidden.concat(ntm_hidden);
                l1.forward(hidden)
            });
        trainer.run(&schedule, &settings, &dataloader);
    }
}

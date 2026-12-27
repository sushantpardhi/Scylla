//go:build arm64

#include "textflag.h"

// func screluDot256(vals, weights *[256]int16) int64
// Computes sum_{i=0..255} int64(clamp(vals[i], 0, 255)^2) * int64(weights[i])
// Unrolled 2x (16 int16 elements per iteration) with 4 int64x2 accumulators to hide latency.
TEXT ·screluDot256(SB), NOSPLIT, $0-24
	MOVD vals+0(FP), R0
	MOVD weights+8(FP), R1

	// V26 = [0, ...] (8H), V27 = [255, ...] (8H)
	VEOR V26.B16, V26.B16, V26.B16
	MOVD $255, R2
	VDUP R2, V27.H8

	// V28, V29, V30, V31 = int64x2 accumulators = 0
	VEOR V28.B16, V28.B16, V28.B16
	VEOR V29.B16, V29.B16, V29.B16
	VEOR V30.B16, V30.B16, V30.B16
	VEOR V31.B16, V31.B16, V31.B16

	MOVD $16, R3 // 16 * 16 = 256 int16 elements

loop_screlu:
	VLD1.P 32(R0), [V0.H8, V1.H8]
	VLD1.P 32(R1), [V2.H8, V3.H8]

	// First 8 elements (V0, V2) -> V28, V29
	// SMAX V0.8H, V0.8H, V26.8H; SMIN V0.8H, V0.8H, V27.8H
	WORD $0x4e7a6400
	WORD $0x4e7b6c00
	// Second 8 elements (V1, V3) -> V30, V31
	// SMAX V1.8H, V1.8H, V26.8H; SMIN V1.8H, V1.8H, V27.8H
	WORD $0x4e7a6421
	WORD $0x4e7b6c21

	// SMULL/SMULL2 V4/V5 = V0 * V2
	WORD $0x0e62c004
	WORD $0x4e62c005
	// SMULL/SMULL2 V6/V7 = V1 * V3
	WORD $0x0e63c026
	WORD $0x4e63c027

	// SSHLL/SSHLL2 V8/V9 = int32(V0)
	WORD $0x0f10a408
	WORD $0x4f10a409
	// SSHLL/SSHLL2 V10/V11 = int32(V1)
	WORD $0x0f10a42a
	WORD $0x4f10a42b

	// V28/V29 += SMLAL(V4/V5, V8/V9)
	WORD $0x0ea8809c
	WORD $0x4ea8809d
	WORD $0x0ea980bc
	WORD $0x4ea980bd

	// V30/V31 += SMLAL(V6/V7, V10/V11)
	WORD $0x0eaa80de
	WORD $0x4eaa80df
	WORD $0x0eab80fe
	WORD $0x4eab80ff

	SUBS $1, R3, R3
	BNE loop_screlu

	// Horizontal sum of V28 + V29 + V30 + V31
	VADD V28.D2, V29.D2, V28.D2
	VADD V30.D2, V31.D2, V30.D2
	VADD V28.D2, V30.D2, V28.D2
	VMOV V28.D[0], R4
	VMOV V28.D[1], R5
	ADD R5, R4, R4
	MOVD R4, ret+16(FP)
	RET

// func addSub256(dst, src, add, sub *[256]int16)
TEXT ·addSub256(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD add+16(FP), R2
	MOVD sub+24(FP), R3
	MOVD $16, R4 // 16 * 16 = 256 int16 elements

loop_addsub:
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VLD1.P 32(R2), [V2.H8, V3.H8]
	VLD1.P 32(R3), [V4.H8, V5.H8]
	VADD V2.H8, V0.H8, V0.H8
	VADD V3.H8, V1.H8, V1.H8
	VSUB V4.H8, V0.H8, V0.H8
	VSUB V5.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS $1, R4, R4
	BNE loop_addsub
	RET

// func addSubSub256(dst, src, add, sub1, sub2 *[256]int16)
TEXT ·addSubSub256(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD add+16(FP), R2
	MOVD sub1+24(FP), R3
	MOVD sub2+32(FP), R4
	MOVD $16, R5

loop_addsubsub:
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VLD1.P 32(R2), [V2.H8, V3.H8]
	VLD1.P 32(R3), [V4.H8, V5.H8]
	VLD1.P 32(R4), [V6.H8, V7.H8]
	VADD V2.H8, V0.H8, V0.H8
	VADD V3.H8, V1.H8, V1.H8
	VSUB V4.H8, V0.H8, V0.H8
	VSUB V5.H8, V1.H8, V1.H8
	VSUB V6.H8, V0.H8, V0.H8
	VSUB V7.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS $1, R5, R5
	BNE loop_addsubsub
	RET

// func addAddSubSub256(dst, src, add1, add2, sub1, sub2 *[256]int16)
TEXT ·addAddSubSub256(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD add1+16(FP), R2
	MOVD add2+24(FP), R3
	MOVD sub1+32(FP), R4
	MOVD sub2+40(FP), R5
	MOVD $16, R6

loop_addaddsubsub:
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VLD1.P 32(R2), [V2.H8, V3.H8]
	VLD1.P 32(R3), [V4.H8, V5.H8]
	VLD1.P 32(R4), [V6.H8, V7.H8]
	VLD1.P 32(R5), [V8.H8, V9.H8]
	VADD V2.H8, V0.H8, V0.H8
	VADD V3.H8, V1.H8, V1.H8
	VADD V4.H8, V0.H8, V0.H8
	VADD V5.H8, V1.H8, V1.H8
	VSUB V6.H8, V0.H8, V0.H8
	VSUB V7.H8, V1.H8, V1.H8
	VSUB V8.H8, V0.H8, V0.H8
	VSUB V9.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS $1, R6, R6
	BNE loop_addaddsubsub
	RET

// func addFeature256(acc, row *[256]int16)
TEXT ·addFeature256(SB), NOSPLIT, $0-16
	MOVD acc+0(FP), R0
	MOVD row+8(FP), R1
	MOVD $8, R2 // 8 * 32 = 256 int16 elements

loop_addfeat:
	VLD1 (R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	VLD1.P 64(R1), [V4.H8, V5.H8, V6.H8, V7.H8]
	VADD V4.H8, V0.H8, V0.H8
	VADD V5.H8, V1.H8, V1.H8
	VADD V6.H8, V2.H8, V2.H8
	VADD V7.H8, V3.H8, V3.H8
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R0)
	SUBS $1, R2, R2
	BNE loop_addfeat
	RET

// func subFeature256(acc, row *[256]int16)
TEXT ·subFeature256(SB), NOSPLIT, $0-16
	MOVD acc+0(FP), R0
	MOVD row+8(FP), R1
	MOVD $8, R2 // 8 * 32 = 256 int16 elements

loop_subfeat:
	VLD1 (R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	VLD1.P 64(R1), [V4.H8, V5.H8, V6.H8, V7.H8]
	VSUB V4.H8, V0.H8, V0.H8
	VSUB V5.H8, V1.H8, V1.H8
	VSUB V6.H8, V2.H8, V2.H8
	VSUB V7.H8, V3.H8, V3.H8
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R0)
	SUBS $1, R2, R2
	BNE loop_subfeat
	RET

// func screluDot512(vals, weights *[512]int16) int64
// Computes sum_{i=0..511} int64(clamp(vals[i], 0, 255)^2) * int64(weights[i])
// Unrolled 2x (16 int16 elements per iteration) with 4 int64x2 accumulators.
TEXT ·screluDot512(SB), NOSPLIT, $0-24
	MOVD vals+0(FP), R0
	MOVD weights+8(FP), R1

	// V26 = [0, ...] (8H), V27 = [255, ...] (8H)
	VEOR V26.B16, V26.B16, V26.B16
	MOVD $255, R2
	VDUP R2, V27.H8

	// V28, V29, V30, V31 = int64x2 accumulators = 0
	VEOR V28.B16, V28.B16, V28.B16
	VEOR V29.B16, V29.B16, V29.B16
	VEOR V30.B16, V30.B16, V30.B16
	VEOR V31.B16, V31.B16, V31.B16

	MOVD $32, R3 // 32 * 16 = 512 int16 elements

loop_screlu512:
	VLD1.P 32(R0), [V0.H8, V1.H8]
	VLD1.P 32(R1), [V2.H8, V3.H8]

	// First 8 elements (V0, V2) -> V28, V29
	// SMAX V0.8H, V0.8H, V26.8H; SMIN V0.8H, V0.8H, V27.8H
	WORD $0x4e7a6400
	WORD $0x4e7b6c00
	// Second 8 elements (V1, V3) -> V30, V31
	// SMAX V1.8H, V1.8H, V26.8H; SMIN V1.8H, V1.8H, V27.8H
	WORD $0x4e7a6421
	WORD $0x4e7b6c21

	// SMULL/SMULL2 V4/V5 = V0 * V2
	WORD $0x0e62c004
	WORD $0x4e62c005
	// SMULL/SMULL2 V6/V7 = V1 * V3
	WORD $0x0e63c026
	WORD $0x4e63c027

	// SSHLL/SSHLL2 V8/V9 = int32(V0)
	WORD $0x0f10a408
	WORD $0x4f10a409
	// SSHLL/SSHLL2 V10/V11 = int32(V1)
	WORD $0x0f10a42a
	WORD $0x4f10a42b

	// V28/V29 += SMLAL(V4/V5, V8/V9)
	WORD $0x0ea8809c
	WORD $0x4ea8809d
	WORD $0x0ea980bc
	WORD $0x4ea980bd

	// V30/V31 += SMLAL(V6/V7, V10/V11)
	WORD $0x0eaa80de
	WORD $0x4eaa80df
	WORD $0x0eab80fe
	WORD $0x4eab80ff

	SUBS $1, R3, R3
	BNE loop_screlu512

	// Horizontal sum of V28 + V29 + V30 + V31
	VADD V28.D2, V29.D2, V28.D2
	VADD V30.D2, V31.D2, V30.D2
	VADD V28.D2, V30.D2, V28.D2
	VMOV V28.D[0], R4
	VMOV V28.D[1], R5
	ADD R5, R4, R4
	MOVD R4, ret+16(FP)
	RET

// func addSub512(dst, src, add, sub *[512]int16)
TEXT ·addSub512(SB), NOSPLIT, $0-32
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD add+16(FP), R2
	MOVD sub+24(FP), R3
	MOVD $32, R4 // 32 * 16 = 512 int16 elements

loop_addsub512:
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VLD1.P 32(R2), [V2.H8, V3.H8]
	VLD1.P 32(R3), [V4.H8, V5.H8]
	VADD V2.H8, V0.H8, V0.H8
	VADD V3.H8, V1.H8, V1.H8
	VSUB V4.H8, V0.H8, V0.H8
	VSUB V5.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS $1, R4, R4
	BNE loop_addsub512
	RET

// func addSubSub512(dst, src, add, sub1, sub2 *[512]int16)
TEXT ·addSubSub512(SB), NOSPLIT, $0-40
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD add+16(FP), R2
	MOVD sub1+24(FP), R3
	MOVD sub2+32(FP), R4
	MOVD $32, R5

loop_addsubsub512:
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VLD1.P 32(R2), [V2.H8, V3.H8]
	VLD1.P 32(R3), [V4.H8, V5.H8]
	VLD1.P 32(R4), [V6.H8, V7.H8]
	VADD V2.H8, V0.H8, V0.H8
	VADD V3.H8, V1.H8, V1.H8
	VSUB V4.H8, V0.H8, V0.H8
	VSUB V5.H8, V1.H8, V1.H8
	VSUB V6.H8, V0.H8, V0.H8
	VSUB V7.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS $1, R5, R5
	BNE loop_addsubsub512
	RET

// func addAddSubSub512(dst, src, add1, add2, sub1, sub2 *[512]int16)
TEXT ·addAddSubSub512(SB), NOSPLIT, $0-48
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD add1+16(FP), R2
	MOVD add2+24(FP), R3
	MOVD sub1+32(FP), R4
	MOVD sub2+40(FP), R5
	MOVD $32, R6

loop_addaddsubsub512:
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VLD1.P 32(R2), [V2.H8, V3.H8]
	VLD1.P 32(R3), [V4.H8, V5.H8]
	VLD1.P 32(R4), [V6.H8, V7.H8]
	VLD1.P 32(R5), [V8.H8, V9.H8]
	VADD V2.H8, V0.H8, V0.H8
	VADD V3.H8, V1.H8, V1.H8
	VADD V4.H8, V0.H8, V0.H8
	VADD V5.H8, V1.H8, V1.H8
	VSUB V6.H8, V0.H8, V0.H8
	VSUB V7.H8, V1.H8, V1.H8
	VSUB V8.H8, V0.H8, V0.H8
	VSUB V9.H8, V1.H8, V1.H8
	VST1.P [V0.H8, V1.H8], 32(R0)
	SUBS $1, R6, R6
	BNE loop_addaddsubsub512
	RET

// func addFeature512(acc, row *[512]int16)
TEXT ·addFeature512(SB), NOSPLIT, $0-16
	MOVD acc+0(FP), R0
	MOVD row+8(FP), R1
	MOVD $16, R2 // 16 * 32 = 512 int16 elements

loop_addfeat512:
	VLD1 (R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	VLD1.P 64(R1), [V4.H8, V5.H8, V6.H8, V7.H8]
	VADD V4.H8, V0.H8, V0.H8
	VADD V5.H8, V1.H8, V1.H8
	VADD V6.H8, V2.H8, V2.H8
	VADD V7.H8, V3.H8, V3.H8
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R0)
	SUBS $1, R2, R2
	BNE loop_addfeat512
	RET

// func subFeature512(acc, row *[512]int16)
TEXT ·subFeature512(SB), NOSPLIT, $0-16
	MOVD acc+0(FP), R0
	MOVD row+8(FP), R1
	MOVD $16, R2 // 16 * 32 = 512 int16 elements

loop_subfeat512:
	VLD1 (R0), [V0.H8, V1.H8, V2.H8, V3.H8]
	VLD1.P 64(R1), [V4.H8, V5.H8, V6.H8, V7.H8]
	VSUB V4.H8, V0.H8, V0.H8
	VSUB V5.H8, V1.H8, V1.H8
	VSUB V6.H8, V2.H8, V2.H8
	VSUB V7.H8, V3.H8, V3.H8
	VST1.P [V0.H8, V1.H8, V2.H8, V3.H8], 64(R0)
	SUBS $1, R2, R2
	BNE loop_subfeat512
	RET

// func screluDot256Fast(vals, weights *[256]int16) int64
// Requires all weights in [-128, 127] so clamp(v, 0, 255)*w fits signed int16
// and sum fits signed int32 before widening to int64.
TEXT ·screluDot256Fast(SB), NOSPLIT, $0-24
	MOVD vals+0(FP), R0
	MOVD weights+8(FP), R1

	VEOR V26.B16, V26.B16, V26.B16
	MOVD $255, R2
	VDUP R2, V27.H8

	VEOR V28.B16, V28.B16, V28.B16
	VEOR V29.B16, V29.B16, V29.B16
	VEOR V30.B16, V30.B16, V30.B16
	VEOR V31.B16, V31.B16, V31.B16

	MOVD $16, R3 // 16 * 16 = 256 int16 elements

loop_screlu256_fast:
	VLD1.P 32(R0), [V0.H8, V1.H8]
	VLD1.P 32(R1), [V2.H8, V3.H8]

	// SMAX/SMIN clamp to [0, 255]
	WORD $0x4e7a6400
	WORD $0x4e7b6c00
	WORD $0x4e7a6421
	WORD $0x4e7b6c21

	// MUL V4.8H = V0.8H * V2.8H, MUL V5.8H = V1.8H * V3.8H
	WORD $0x4e629c04
	WORD $0x4e639c25

	// SMLAL/SMLAL2 int16*int16 -> int32 accumulators V28..V31
	WORD $0x0e60809c
	WORD $0x4e60809d
	WORD $0x0e6180be
	WORD $0x4e6180bf

	SUBS $1, R3, R3
	BNE loop_screlu256_fast

	// Pairwise widen int32x4 -> int64x2 (SADDLP Vd.2D, Vn.4S)
	WORD $0x4ea02b9c
	WORD $0x4ea02bbd
	WORD $0x4ea02bde
	WORD $0x4ea02bff

	VADD V28.D2, V29.D2, V28.D2
	VADD V30.D2, V31.D2, V30.D2
	VADD V28.D2, V30.D2, V28.D2
	VMOV V28.D[0], R4
	VMOV V28.D[1], R5
	ADD R5, R4, R4
	MOVD R4, ret+16(FP)
	RET

// func screluDot512Fast(vals, weights *[512]int16) int64
// Requires all weights in [-128, 127].
TEXT ·screluDot512Fast(SB), NOSPLIT, $0-24
	MOVD vals+0(FP), R0
	MOVD weights+8(FP), R1

	VEOR V26.B16, V26.B16, V26.B16
	MOVD $255, R2
	VDUP R2, V27.H8

	VEOR V28.B16, V28.B16, V28.B16
	VEOR V29.B16, V29.B16, V29.B16
	VEOR V30.B16, V30.B16, V30.B16
	VEOR V31.B16, V31.B16, V31.B16

	MOVD $32, R3 // 32 * 16 = 512 int16 elements

loop_screlu512_fast:
	VLD1.P 32(R0), [V0.H8, V1.H8]
	VLD1.P 32(R1), [V2.H8, V3.H8]

	// SMAX/SMIN clamp to [0, 255]
	WORD $0x4e7a6400
	WORD $0x4e7b6c00
	WORD $0x4e7a6421
	WORD $0x4e7b6c21

	// MUL V4.8H = V0.8H * V2.8H, MUL V5.8H = V1.8H * V3.8H
	WORD $0x4e629c04
	WORD $0x4e639c25

	// SMLAL/SMLAL2 int16*int16 -> int32 accumulators V28..V31
	WORD $0x0e60809c
	WORD $0x4e60809d
	WORD $0x0e6180be
	WORD $0x4e6180bf

	SUBS $1, R3, R3
	BNE loop_screlu512_fast

	// Pairwise widen int32x4 -> int64x2 (SADDLP Vd.2D, Vn.4S)
	WORD $0x4ea02b9c
	WORD $0x4ea02bbd
	WORD $0x4ea02bde
	WORD $0x4ea02bff

	VADD V28.D2, V29.D2, V28.D2
	VADD V30.D2, V31.D2, V30.D2
	VADD V28.D2, V30.D2, V28.D2
	VMOV V28.D[0], R4
	VMOV V28.D[1], R5
	ADD R5, R4, R4
	MOVD R4, ret+16(FP)
	RET

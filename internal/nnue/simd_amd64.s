//go:build amd64

#include "textflag.h"

// func detectAVX2() bool
// Checks OSXSAVE (CPUID.1:ECX.27), AVX (CPUID.1:ECX.28), XCR0[2:1]==11b, and AVX2 (CPUID.7.0:EBX.5).
TEXT ·detectAVX2(SB), NOSPLIT, $0-1
	MOVL $1, AX
	XORL CX, CX
	CPUID
	ANDL $0x18000000, CX // OSXSAVE | AVX
	CMPL CX, $0x18000000
	JNE no_avx2

	XORL CX, CX
	XGETBV
	ANDL $0x6, AX // XMM + YMM state enabled by OS
	CMPL AX, $0x6
	JNE no_avx2

	MOVL $7, AX
	XORL CX, CX
	CPUID
	TESTL $0x20, BX // AVX2 bit 5
	JZ no_avx2

	MOVB $1, ret+0(FP)
	RET

no_avx2:
	MOVB $0, ret+0(FP)
	RET

// func screluDot256AVX2(vals, weights *[256]int16) int64
// Exact int64 accumulation: clamp(vals[i], 0, 255)^2 * weights[i] fits in int32
// (max 65025 * 32767 = 2.13e9 < INT32_MAX), then sign-extended and summed in int64.
TEXT ·screluDot256AVX2(SB), NOSPLIT, $0-24
	MOVQ vals+0(FP), SI
	MOVQ weights+8(FP), DI

	VPXOR Y14, Y14, Y14 // zero
	MOVL $0x00FF00FF, AX
	VMOVD AX, X15
	VPBROADCASTD X15, Y15 // [255, 255, ...] (16 x int16)

	VPXOR Y12, Y12, Y12 // int64x4 acc0
	VPXOR Y13, Y13, Y13 // int64x4 acc1

	MOVQ $16, CX // 16 * 16 = 256 int16 elements

loop_screlu_avx2:
	VMOVDQU (SI), Y0 // 16 x int16 vals
	VMOVDQU (DI), Y1 // 16 x int16 weights

	VPMAXSW Y14, Y0, Y0 // clamp >= 0
	VPMINSW Y15, Y0, Y0 // clamp <= 255

	// Low 8 int16 -> 8 int32
	VPMOVSXWD X0, Y2 // u_lo (8 x int32)
	VPMOVSXWD X1, Y3 // w_lo (8 x int32)
	VPMULLD Y2, Y2, Y2 // u_lo^2 (8 x int32)
	VPMULLD Y2, Y3, Y2 // u_lo^2 * w_lo (8 x int32, exact)

	// Accumulate low 4 and high 4 of Y2 into Y12, Y13 (int64x4)
	VPMOVSXDQ X2, Y4
	VPADDQ Y4, Y12, Y12
	VEXTRACTI128 $1, Y2, X5
	VPMOVSXDQ X5, Y5
	VPADDQ Y5, Y13, Y13

	// High 8 int16 -> 8 int32
	VEXTRACTI128 $1, Y0, X6
	VEXTRACTI128 $1, Y1, X7
	VPMOVSXWD X6, Y6 // u_hi (8 x int32)
	VPMOVSXWD X7, Y7 // w_hi (8 x int32)
	VPMULLD Y6, Y6, Y6 // u_hi^2 (8 x int32)
	VPMULLD Y6, Y7, Y6 // u_hi^2 * w_hi (8 x int32, exact)

	VPMOVSXDQ X6, Y8
	VPADDQ Y8, Y12, Y12
	VEXTRACTI128 $1, Y6, X9
	VPMOVSXDQ X9, Y9
	VPADDQ Y9, Y13, Y13

	ADDQ $32, SI
	ADDQ $32, DI
	DECQ CX
	JNZ loop_screlu_avx2

	// Horizontal sum of Y12 + Y13 (4 x int64)
	VPADDQ Y13, Y12, Y12
	VEXTRACTI128 $1, Y12, X13
	VPADDQ X13, X12, X12
	VMOVQ X12, AX
	VPEXTRQ $1, X12, DX
	ADDQ DX, AX
	VZEROUPPER
	MOVQ AX, ret+16(FP)
	RET

// func addSub256AVX2(dst, src, add, sub *[256]int16)
TEXT ·addSub256AVX2(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ add+16(FP), DX
	MOVQ sub+24(FP), CX
	MOVQ $8, R8 // 8 * 32 = 256 int16 elements

loop_addsub_avx2:
	VMOVDQU (SI), Y0
	VMOVDQU 32(SI), Y1
	VPADDW (DX), Y0, Y0
	VPADDW 32(DX), Y1, Y1
	VPSUBW (CX), Y0, Y0
	VPSUBW 32(CX), Y1, Y1
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	ADDQ $64, DI
	ADDQ $64, SI
	ADDQ $64, DX
	ADDQ $64, CX
	DECQ R8
	JNZ loop_addsub_avx2
	VZEROUPPER
	RET

// func addSubSub256AVX2(dst, src, add, sub1, sub2 *[256]int16)
TEXT ·addSubSub256AVX2(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ add+16(FP), DX
	MOVQ sub1+24(FP), CX
	MOVQ sub2+32(FP), R9
	MOVQ $8, R8

loop_addsubsub_avx2:
	VMOVDQU (SI), Y0
	VMOVDQU 32(SI), Y1
	VPADDW (DX), Y0, Y0
	VPADDW 32(DX), Y1, Y1
	VPSUBW (CX), Y0, Y0
	VPSUBW 32(CX), Y1, Y1
	VPSUBW (R9), Y0, Y0
	VPSUBW 32(R9), Y1, Y1
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	ADDQ $64, DI
	ADDQ $64, SI
	ADDQ $64, DX
	ADDQ $64, CX
	ADDQ $64, R9
	DECQ R8
	JNZ loop_addsubsub_avx2
	VZEROUPPER
	RET

// func addAddSubSub256AVX2(dst, src, add1, add2, sub1, sub2 *[256]int16)
TEXT ·addAddSubSub256AVX2(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ add1+16(FP), DX
	MOVQ add2+24(FP), CX
	MOVQ sub1+32(FP), R9
	MOVQ sub2+40(FP), R10
	MOVQ $8, R8

loop_addaddsubsub_avx2:
	VMOVDQU (SI), Y0
	VMOVDQU 32(SI), Y1
	VPADDW (DX), Y0, Y0
	VPADDW 32(DX), Y1, Y1
	VPADDW (CX), Y0, Y0
	VPADDW 32(CX), Y1, Y1
	VPSUBW (R9), Y0, Y0
	VPSUBW 32(R9), Y1, Y1
	VPSUBW (R10), Y0, Y0
	VPSUBW 32(R10), Y1, Y1
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	ADDQ $64, DI
	ADDQ $64, SI
	ADDQ $64, DX
	ADDQ $64, CX
	ADDQ $64, R9
	ADDQ $64, R10
	DECQ R8
	JNZ loop_addaddsubsub_avx2
	VZEROUPPER
	RET

// func addFeature256AVX2(acc, row *[256]int16)
TEXT ·addFeature256AVX2(SB), NOSPLIT, $0-16
	MOVQ acc+0(FP), DI
	MOVQ row+8(FP), SI
	MOVQ $8, CX // 8 * 32 = 256 int16 elements

loop_addfeat_avx2:
	VMOVDQU (DI), Y0
	VMOVDQU 32(DI), Y1
	VPADDW (SI), Y0, Y0
	VPADDW 32(SI), Y1, Y1
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	ADDQ $64, DI
	ADDQ $64, SI
	DECQ CX
	JNZ loop_addfeat_avx2
	VZEROUPPER
	RET

// func subFeature256AVX2(acc, row *[256]int16)
TEXT ·subFeature256AVX2(SB), NOSPLIT, $0-16
	MOVQ acc+0(FP), DI
	MOVQ row+8(FP), SI
	MOVQ $8, CX // 8 * 32 = 256 int16 elements

loop_subfeat_avx2:
	VMOVDQU (DI), Y0
	VMOVDQU 32(DI), Y1
	VPSUBW (SI), Y0, Y0
	VPSUBW 32(SI), Y1, Y1
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	ADDQ $64, DI
	ADDQ $64, SI
	DECQ CX
	JNZ loop_subfeat_avx2
	VZEROUPPER
	RET

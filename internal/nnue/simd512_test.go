package nnue

import (
	"math/rand"
	"testing"
)

func TestSIMD512Parity(t *testing.T) {
	rng := rand.New(rand.NewSource(20261226))
	var src, add1, add2, sub1, sub2, w [MaxHiddenSize]int16
	for trial := 0; trial < 32; trial++ {
		for i := 0; i < MaxHiddenSize; i++ {
			src[i] = int16(rng.Intn(1000) - 500)
			add1[i] = int16(rng.Intn(1000) - 500)
			add2[i] = int16(rng.Intn(1000) - 500)
			sub1[i] = int16(rng.Intn(1000) - 500)
			sub2[i] = int16(rng.Intn(1000) - 500)
			w[i] = int16(rng.Intn(255) - 127)
		}
		if trial == 0 {
			src[0], src[1], src[2], src[511] = -32768, 0, 255, 32767
			w[0], w[1], w[2], w[511] = -127, 127, 64, -64
		}

		// screluDot512 vs 2x screluDot256
		gotDot := screluDot512(&src, &w)
		wantDot := screluDot256((*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(w[:HiddenSize])) +
			screluDot256((*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(w[HiddenSize:MaxHiddenSize]))
		if gotDot != wantDot {
			t.Fatalf("trial %d: screluDot512=%d != 2x256=%d", trial, gotDot, wantDot)
		}
		wantGo := screluDot256Go((*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(w[:HiddenSize])) +
			screluDot256Go((*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(w[HiddenSize:MaxHiddenSize]))
		if gotDot != wantGo {
			t.Fatalf("trial %d: screluDot512=%d != Go=%d", trial, gotDot, wantGo)
		}

		// screluDot256Fast & screluDot512Fast bit-exact parity
		if trial == 0 {
			w[0], w[1], w[2], w[511] = -128, 127, -128, 127
			wantGo = screluDot256Go((*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(w[:HiddenSize])) +
				screluDot256Go((*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(w[HiddenSize:MaxHiddenSize]))
		}
		got256Fast := screluDot256Fast((*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(w[:HiddenSize]))
		want256Go := screluDot256Go((*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(w[:HiddenSize]))
		if got256Fast != want256Go {
			t.Fatalf("trial %d: screluDot256Fast=%d != Go=%d", trial, got256Fast, want256Go)
		}
		got512Fast := screluDot512Fast(&src, &w)
		if got512Fast != wantGo {
			t.Fatalf("trial %d: screluDot512Fast=%d != Go=%d", trial, got512Fast, wantGo)
		}

		// addSub512
		var got, want [MaxHiddenSize]int16
		addSub512(&got, &src, &add1, &sub1)
		addSub256((*[HiddenSize]int16)(want[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add1[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]))
		addSub256((*[HiddenSize]int16)(want[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]))
		if got != want {
			t.Fatalf("trial %d: addSub512 mismatch", trial)
		}

		// addSubSub512
		addSubSub512(&got, &src, &add1, &sub1, &sub2)
		addSubSub256((*[HiddenSize]int16)(want[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add1[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]), (*[HiddenSize]int16)(sub2[:HiddenSize]))
		addSubSub256((*[HiddenSize]int16)(want[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub2[HiddenSize:MaxHiddenSize]))
		if got != want {
			t.Fatalf("trial %d: addSubSub512 mismatch", trial)
		}

		// addAddSubSub512
		addAddSubSub512(&got, &src, &add1, &add2, &sub1, &sub2)
		addAddSubSub256((*[HiddenSize]int16)(want[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add1[:HiddenSize]), (*[HiddenSize]int16)(add2[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]), (*[HiddenSize]int16)(sub2[:HiddenSize]))
		addAddSubSub256((*[HiddenSize]int16)(want[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add2[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub2[HiddenSize:MaxHiddenSize]))
		if got != want {
			t.Fatalf("trial %d: addAddSubSub512 mismatch", trial)
		}

		// addFeature512
		got = src
		want = src
		addFeature512(&got, &add1)
		addFeature256((*[HiddenSize]int16)(want[:HiddenSize]), (*[HiddenSize]int16)(add1[:HiddenSize]))
		addFeature256((*[HiddenSize]int16)(want[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add1[HiddenSize:MaxHiddenSize]))
		if got != want {
			t.Fatalf("trial %d: addFeature512 mismatch", trial)
		}

		// subFeature512
		got = src
		want = src
		subFeature512(&got, &sub1)
		subFeature256((*[HiddenSize]int16)(want[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]))
		subFeature256((*[HiddenSize]int16)(want[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]))
		if got != want {
			t.Fatalf("trial %d: subFeature512 mismatch", trial)
		}
	}
}

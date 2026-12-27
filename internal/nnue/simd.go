package nnue

func screluDot256Go(vals *[HiddenSize]int16, weights *[HiddenSize]int16) int64 {
	var sum int64
	for i := 0; i < HiddenSize; i++ {
		u := clampInt16(vals[i])
		sum += (u * u) * int64(weights[i])
	}
	return sum
}

func addSub256Go(dst, src, add, sub *[HiddenSize]int16) {
	for i := 0; i < HiddenSize; i++ {
		dst[i] = src[i] + add[i] - sub[i]
	}
}

func addSubSub256Go(dst, src, add, sub1, sub2 *[HiddenSize]int16) {
	for i := 0; i < HiddenSize; i++ {
		dst[i] = src[i] + add[i] - sub1[i] - sub2[i]
	}
}

func addAddSubSub256Go(dst, src, add1, add2, sub1, sub2 *[HiddenSize]int16) {
	for i := 0; i < HiddenSize; i++ {
		dst[i] = src[i] + add1[i] + add2[i] - sub1[i] - sub2[i]
	}
}

func addFeature256Go(acc, row *[HiddenSize]int16) {
	for i := 0; i < HiddenSize; i++ {
		acc[i] += row[i]
	}
}

func subFeature256Go(acc, row *[HiddenSize]int16) {
	for i := 0; i < HiddenSize; i++ {
		acc[i] -= row[i]
	}
}

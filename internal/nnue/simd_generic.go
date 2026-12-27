//go:build !arm64 && !amd64

package nnue

func screluDot256(vals, weights *[HiddenSize]int16) int64 {
	return screluDot256Go(vals, weights)
}

func addSub256(dst, src, add, sub *[HiddenSize]int16) {
	addSub256Go(dst, src, add, sub)
}

func addSubSub256(dst, src, add, sub1, sub2 *[HiddenSize]int16) {
	addSubSub256Go(dst, src, add, sub1, sub2)
}

func addAddSubSub256(dst, src, add1, add2, sub1, sub2 *[HiddenSize]int16) {
	addAddSubSub256Go(dst, src, add1, add2, sub1, sub2)
}

func addFeature256(acc, row *[HiddenSize]int16) {
	addFeature256Go(acc, row)
}

func subFeature256(acc, row *[HiddenSize]int16) {
	subFeature256Go(acc, row)
}

func screluDot256Fast(vals, weights *[HiddenSize]int16) int64 {
	return screluDot256Go(vals, weights)
}

func screluDot512Fast(vals, weights *[MaxHiddenSize]int16) int64 {
	return screluDot512(vals, weights)
}

func screluDot512(vals, weights *[MaxHiddenSize]int16) int64 {
	return screluDot256Go((*[HiddenSize]int16)(vals[:HiddenSize]), (*[HiddenSize]int16)(weights[:HiddenSize])) +
		screluDot256Go((*[HiddenSize]int16)(vals[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(weights[HiddenSize:MaxHiddenSize]))
}

func addSub512(dst, src, add, sub *[MaxHiddenSize]int16) {
	addSub256Go((*[HiddenSize]int16)(dst[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add[:HiddenSize]), (*[HiddenSize]int16)(sub[:HiddenSize]))
	addSub256Go((*[HiddenSize]int16)(dst[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub[HiddenSize:MaxHiddenSize]))
}

func addSubSub512(dst, src, add, sub1, sub2 *[MaxHiddenSize]int16) {
	addSubSub256Go((*[HiddenSize]int16)(dst[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]), (*[HiddenSize]int16)(sub2[:HiddenSize]))
	addSubSub256Go((*[HiddenSize]int16)(dst[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub2[HiddenSize:MaxHiddenSize]))
}

func addAddSubSub512(dst, src, add1, add2, sub1, sub2 *[MaxHiddenSize]int16) {
	addAddSubSub256Go((*[HiddenSize]int16)(dst[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add1[:HiddenSize]), (*[HiddenSize]int16)(add2[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]), (*[HiddenSize]int16)(sub2[:HiddenSize]))
	addAddSubSub256Go((*[HiddenSize]int16)(dst[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add2[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub2[HiddenSize:MaxHiddenSize]))
}

func addFeature512(acc, row *[MaxHiddenSize]int16) {
	addFeature256Go((*[HiddenSize]int16)(acc[:HiddenSize]), (*[HiddenSize]int16)(row[:HiddenSize]))
	addFeature256Go((*[HiddenSize]int16)(acc[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(row[HiddenSize:MaxHiddenSize]))
}

func subFeature512(acc, row *[MaxHiddenSize]int16) {
	subFeature256Go((*[HiddenSize]int16)(acc[:HiddenSize]), (*[HiddenSize]int16)(row[:HiddenSize]))
	subFeature256Go((*[HiddenSize]int16)(acc[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(row[HiddenSize:MaxHiddenSize]))
}

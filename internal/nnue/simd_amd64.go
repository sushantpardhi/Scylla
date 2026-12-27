//go:build amd64

package nnue

var hasAVX2 bool

func init() {
	hasAVX2 = detectAVX2()
}

//go:noescape
func detectAVX2() bool

//go:noescape
func screluDot256AVX2(vals, weights *[HiddenSize]int16) int64

//go:noescape
func addSub256AVX2(dst, src, add, sub *[HiddenSize]int16)

//go:noescape
func addSubSub256AVX2(dst, src, add, sub1, sub2 *[HiddenSize]int16)

//go:noescape
func addAddSubSub256AVX2(dst, src, add1, add2, sub1, sub2 *[HiddenSize]int16)

//go:noescape
func addFeature256AVX2(acc, row *[HiddenSize]int16)

//go:noescape
func subFeature256AVX2(acc, row *[HiddenSize]int16)

func screluDot256(vals, weights *[HiddenSize]int16) int64 {
	if hasAVX2 {
		return screluDot256AVX2(vals, weights)
	}
	return screluDot256Go(vals, weights)
}

func addSub256(dst, src, add, sub *[HiddenSize]int16) {
	if hasAVX2 {
		addSub256AVX2(dst, src, add, sub)
		return
	}
	addSub256Go(dst, src, add, sub)
}

func addSubSub256(dst, src, add, sub1, sub2 *[HiddenSize]int16) {
	if hasAVX2 {
		addSubSub256AVX2(dst, src, add, sub1, sub2)
		return
	}
	addSubSub256Go(dst, src, add, sub1, sub2)
}

func addAddSubSub256(dst, src, add1, add2, sub1, sub2 *[HiddenSize]int16) {
	if hasAVX2 {
		addAddSubSub256AVX2(dst, src, add1, add2, sub1, sub2)
		return
	}
	addAddSubSub256Go(dst, src, add1, add2, sub1, sub2)
}

func addFeature256(acc, row *[HiddenSize]int16) {
	if hasAVX2 {
		addFeature256AVX2(acc, row)
		return
	}
	addFeature256Go(acc, row)
}

func subFeature256(acc, row *[HiddenSize]int16) {
	if hasAVX2 {
		subFeature256AVX2(acc, row)
		return
	}
	subFeature256Go(acc, row)
}

func screluDot256Fast(vals, weights *[HiddenSize]int16) int64 {
	return screluDot256(vals, weights)
}

func screluDot512Fast(vals, weights *[MaxHiddenSize]int16) int64 {
	return screluDot512(vals, weights)
}

func screluDot512(vals, weights *[MaxHiddenSize]int16) int64 {
	return screluDot256((*[HiddenSize]int16)(vals[:HiddenSize]), (*[HiddenSize]int16)(weights[:HiddenSize])) +
		screluDot256((*[HiddenSize]int16)(vals[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(weights[HiddenSize:MaxHiddenSize]))
}

func addSub512(dst, src, add, sub *[MaxHiddenSize]int16) {
	addSub256((*[HiddenSize]int16)(dst[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add[:HiddenSize]), (*[HiddenSize]int16)(sub[:HiddenSize]))
	addSub256((*[HiddenSize]int16)(dst[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub[HiddenSize:MaxHiddenSize]))
}

func addSubSub512(dst, src, add, sub1, sub2 *[MaxHiddenSize]int16) {
	addSubSub256((*[HiddenSize]int16)(dst[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]), (*[HiddenSize]int16)(sub2[:HiddenSize]))
	addSubSub256((*[HiddenSize]int16)(dst[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub2[HiddenSize:MaxHiddenSize]))
}

func addAddSubSub512(dst, src, add1, add2, sub1, sub2 *[MaxHiddenSize]int16) {
	addAddSubSub256((*[HiddenSize]int16)(dst[:HiddenSize]), (*[HiddenSize]int16)(src[:HiddenSize]), (*[HiddenSize]int16)(add1[:HiddenSize]), (*[HiddenSize]int16)(add2[:HiddenSize]), (*[HiddenSize]int16)(sub1[:HiddenSize]), (*[HiddenSize]int16)(sub2[:HiddenSize]))
	addAddSubSub256((*[HiddenSize]int16)(dst[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(src[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(add2[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub1[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(sub2[HiddenSize:MaxHiddenSize]))
}

func addFeature512(acc, row *[MaxHiddenSize]int16) {
	addFeature256((*[HiddenSize]int16)(acc[:HiddenSize]), (*[HiddenSize]int16)(row[:HiddenSize]))
	addFeature256((*[HiddenSize]int16)(acc[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(row[HiddenSize:MaxHiddenSize]))
}

func subFeature512(acc, row *[MaxHiddenSize]int16) {
	subFeature256((*[HiddenSize]int16)(acc[:HiddenSize]), (*[HiddenSize]int16)(row[:HiddenSize]))
	subFeature256((*[HiddenSize]int16)(acc[HiddenSize:MaxHiddenSize]), (*[HiddenSize]int16)(row[HiddenSize:MaxHiddenSize]))
}

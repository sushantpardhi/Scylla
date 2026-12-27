//go:build arm64

package nnue

//go:noescape
func screluDot256(vals, weights *[HiddenSize]int16) int64

//go:noescape
func screluDot256Fast(vals, weights *[HiddenSize]int16) int64

//go:noescape
func screluDot512Fast(vals, weights *[MaxHiddenSize]int16) int64

//go:noescape
func addSub256(dst, src, add, sub *[HiddenSize]int16)

//go:noescape
func addSubSub256(dst, src, add, sub1, sub2 *[HiddenSize]int16)

//go:noescape
func addAddSubSub256(dst, src, add1, add2, sub1, sub2 *[HiddenSize]int16)

//go:noescape
func addFeature256(acc, row *[HiddenSize]int16)

//go:noescape
func subFeature256(acc, row *[HiddenSize]int16)

//go:noescape
func screluDot512(vals, weights *[MaxHiddenSize]int16) int64

//go:noescape
func addSub512(dst, src, add, sub *[MaxHiddenSize]int16)

//go:noescape
func addSubSub512(dst, src, add, sub1, sub2 *[MaxHiddenSize]int16)

//go:noescape
func addAddSubSub512(dst, src, add1, add2, sub1, sub2 *[MaxHiddenSize]int16)

//go:noescape
func addFeature512(acc, row *[MaxHiddenSize]int16)

//go:noescape
func subFeature512(acc, row *[MaxHiddenSize]int16)

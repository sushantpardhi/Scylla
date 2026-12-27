package nnue

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

// Network stores quantized immutable weights for (768*K -> H)x2 -> B SCReLU inference.
// Supports:
//   - v1: (768 -> 256)x2 -> 1
//   - v2: (768 -> 256)x2 -> 8 output buckets
//   - v3: (768*K -> H)x2 -> B with H in {256, 512}, K in {1, 4, 8}, B in {1, 8}, optional horizontal king mirroring
type Network struct {
	Version          uint32
	NumOutputBuckets int
	HiddenSizeDim    int
	NumKingBuckets   int
	MirrorKing       bool
	FastL2           bool // true when all L2 weights are in [-128, 127] (safe for int16->int32 NEON dot)

	// v1 / v2 fixed-size storage (kept for zero-overhead fast path on legacy nets)
	L1Weights       [InputSize][HiddenSize]int16         // Row-major [feature][neuron], scale = QA (255)
	L1Biases        [HiddenSize]int16                    // Scale = QA (255)
	L2Weights       [2 * HiddenSize]int16                // v1 / bucket-0 alias, scale = QB (64)
	L2Bias          int32                                // v1 / bucket-0 alias, scale = QA * QB (16320)
	L2BucketWeights [OutputBuckets][2 * HiddenSize]int16 // [bucket][0..255 Us, 256..511 Them], scale = QB (64)
	L2BucketBias    [OutputBuckets]int32                 // [bucket], scale = QA * QB (16320)

	// v3 variable-width / king-bucket storage
	V3L1Weights []int16 // [NumKingBuckets * InputSize * HiddenSizeDim]
	V3L1Biases  []int16 // [HiddenSizeDim]
	V3L2Weights []int16 // [NumOutputBuckets * 2 * HiddenSizeDim]
	V3L2Bias    []int32 // [NumOutputBuckets]
}

func (n *Network) effectiveHiddenSize() int {
	if n.HiddenSizeDim > 0 {
		return n.HiddenSizeDim
	}
	return HiddenSize
}

// NeedsKingRefresh reports whether moving the given side's king from fromSq to toSq
// changes its king bucket or horizontal mirror orientation.
func (n *Network) NeedsKingRefresh(perspective, fromSq, toSq uint8) bool {
	if n.Version != FormatVersion3 || (n.NumKingBuckets <= 1 && !n.MirrorKing) {
		return false
	}
	if perspective != 0 {
		fromSq ^= 56
		toSq ^= 56
	}
	if n.MirrorKing && ((fromSq&7) >= 4) != ((toSq&7) >= 4) {
		return true
	}
	if n.NumKingBuckets > 1 && KingBucket(fromSq, n.NumKingBuckets) != KingBucket(toSq, n.NumKingBuckets) {
		return true
	}
	return false
}

// ExpectedFileSizeV3 returns the exact binary file size for a v3 network configuration.
func ExpectedFileSizeV3(hiddenSize, outputBuckets, kingBuckets int) int {
	l1w := kingBuckets * InputSize * hiddenSize * 2
	l1b := hiddenSize * 2
	l2w := outputBuckets * 2 * hiddenSize * 2
	l2b := outputBuckets * 4
	return HeaderSizeV3 + l1w + l1b + l2w + l2b
}

// OutputBucket maps total piece count (2..32) to a material output bucket in [0, numBuckets).
func OutputBucket(pieceCount, numBuckets int) int {
	if numBuckets <= 1 {
		return 0
	}
	divisor := (32 + numBuckets - 1) / numBuckets // 4 for 8 buckets
	b := (pieceCount - 2) / divisor
	if b < 0 {
		return 0
	}
	if b >= numBuckets {
		return numBuckets - 1
	}
	return b
}

func LoadFile(path string) (*Network, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return LoadBytes(data)
}

func LoadBytes(data []byte) (*Network, error) {
	if len(data) < HeaderSize {
		return nil, fmt.Errorf("nnue: file too small %d bytes (min header %d)", len(data), HeaderSize)
	}
	if !bytes.Equal(data[0:8], MagicHeader[:]) {
		return nil, fmt.Errorf("nnue: invalid magic header %q", data[0:8])
	}

	version := binary.LittleEndian.Uint32(data[8:12])
	inputSize := binary.LittleEndian.Uint32(data[12:16])
	if inputSize != InputSize {
		return nil, fmt.Errorf("nnue: invalid input size %d (expected %d)", inputSize, InputSize)
	}
	hiddenSize := binary.LittleEndian.Uint32(data[16:20])
	if version != FormatVersion3 && hiddenSize != HiddenSize {
		return nil, fmt.Errorf("nnue: invalid hidden size %d (expected %d)", hiddenSize, HiddenSize)
	}
	qa := binary.LittleEndian.Uint32(data[20:24])
	if qa != QA {
		return nil, fmt.Errorf("nnue: invalid QA %d (expected %d)", qa, QA)
	}
	qb := binary.LittleEndian.Uint32(data[24:28])
	if qb != QB {
		return nil, fmt.Errorf("nnue: invalid QB %d (expected %d)", qb, QB)
	}
	scale := binary.LittleEndian.Uint32(data[28:32])
	if scale != Scale {
		return nil, fmt.Errorf("nnue: invalid scale %d (expected %d)", scale, Scale)
	}

	switch version {
	case FormatVersion:
		if len(data) != ExactFileSize {
			return nil, fmt.Errorf("nnue: invalid v1 file size %d (expected %d)", len(data), ExactFileSize)
		}
		net := &Network{Version: FormatVersion, NumOutputBuckets: 1, HiddenSizeDim: HiddenSize, NumKingBuckets: 1}
		offset := HeaderSize
		for f := 0; f < InputSize; f++ {
			for h := 0; h < HiddenSize; h++ {
				net.L1Weights[f][h] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
				offset += 2
			}
		}
		for h := 0; h < HiddenSize; h++ {
			net.L1Biases[h] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
			offset += 2
		}
		for i := 0; i < 2*HiddenSize; i++ {
			net.L2Weights[i] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
			offset += 2
		}
		net.L2Bias = int32(binary.LittleEndian.Uint32(data[offset : offset+4]))
		for b := 0; b < OutputBuckets; b++ {
			net.L2BucketWeights[b] = net.L2Weights
			net.L2BucketBias[b] = net.L2Bias
		}
		return net, nil

	case FormatVersion2:
		if len(data) < HeaderSizeV2 {
			return nil, fmt.Errorf("nnue: v2 file too small %d bytes (expected header %d)", len(data), HeaderSizeV2)
		}
		buckets := binary.LittleEndian.Uint32(data[32:36])
		if buckets != OutputBuckets {
			return nil, fmt.Errorf("nnue: invalid v2 output buckets %d (expected %d)", buckets, OutputBuckets)
		}
		if len(data) != ExactFileSizeV2 {
			return nil, fmt.Errorf("nnue: invalid v2 file size %d (expected %d)", len(data), ExactFileSizeV2)
		}
		net := &Network{Version: FormatVersion2, NumOutputBuckets: OutputBuckets, HiddenSizeDim: HiddenSize, NumKingBuckets: 1}
		offset := HeaderSizeV2
		for f := 0; f < InputSize; f++ {
			for h := 0; h < HiddenSize; h++ {
				net.L1Weights[f][h] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
				offset += 2
			}
		}
		for h := 0; h < HiddenSize; h++ {
			net.L1Biases[h] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
			offset += 2
		}
		for b := 0; b < OutputBuckets; b++ {
			for i := 0; i < 2*HiddenSize; i++ {
				net.L2BucketWeights[b][i] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
				offset += 2
			}
		}
		for b := 0; b < OutputBuckets; b++ {
			net.L2BucketBias[b] = int32(binary.LittleEndian.Uint32(data[offset : offset+4]))
			offset += 4
		}
		net.L2Weights = net.L2BucketWeights[0]
		net.L2Bias = net.L2BucketBias[0]
		net.RefreshFastL2()
		return net, nil

	case FormatVersion3:
		if len(data) < HeaderSizeV3 {
			return nil, fmt.Errorf("nnue: v3 file too small %d bytes (expected header %d)", len(data), HeaderSizeV3)
		}
		if hiddenSize == 0 || hiddenSize > MaxHiddenSize || hiddenSize%HiddenSize != 0 {
			return nil, fmt.Errorf("nnue: invalid v3 hidden size %d (must be multiple of %d up to %d)", hiddenSize, HiddenSize, MaxHiddenSize)
		}
		outBuckets := int(binary.LittleEndian.Uint32(data[32:36]))
		if outBuckets != 1 && outBuckets != OutputBuckets {
			return nil, fmt.Errorf("nnue: invalid v3 output buckets %d (expected 1 or %d)", outBuckets, OutputBuckets)
		}
		kingBuckets := int(binary.LittleEndian.Uint32(data[36:40]))
		if kingBuckets != 1 && kingBuckets != 4 && kingBuckets != MaxKingBuckets {
			return nil, fmt.Errorf("nnue: invalid v3 king buckets %d (expected 1, 4, or %d)", kingBuckets, MaxKingBuckets)
		}
		flags := binary.LittleEndian.Uint32(data[40:44])
		h := int(hiddenSize)
		expected := ExpectedFileSizeV3(h, outBuckets, kingBuckets)
		if len(data) != expected {
			return nil, fmt.Errorf("nnue: invalid v3 file size %d (expected %d)", len(data), expected)
		}
		net := &Network{
			Version:          FormatVersion3,
			NumOutputBuckets: outBuckets,
			HiddenSizeDim:    h,
			NumKingBuckets:   kingBuckets,
			MirrorKing:       (flags & FlagMirrorKing) != 0,
			V3L1Weights:      make([]int16, kingBuckets*InputSize*h),
			V3L1Biases:       make([]int16, h),
			V3L2Weights:      make([]int16, outBuckets*2*h),
			V3L2Bias:         make([]int32, outBuckets),
		}
		offset := HeaderSizeV3
		for i := range net.V3L1Weights {
			net.V3L1Weights[i] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
			offset += 2
		}
		for i := range net.V3L1Biases {
			net.V3L1Biases[i] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
			offset += 2
		}
		for i := range net.V3L2Weights {
			net.V3L2Weights[i] = int16(binary.LittleEndian.Uint16(data[offset : offset+2]))
			offset += 2
		}
		for i := range net.V3L2Bias {
			net.V3L2Bias[i] = int32(binary.LittleEndian.Uint32(data[offset : offset+4]))
			offset += 4
		}
		net.RefreshFastL2()
		return net, nil

	default:
		return nil, fmt.Errorf("nnue: unsupported format version %d (expected 1, 2, or 3)", version)
	}
}

func (n *Network) SaveFile(path string) error {
	if n.Version == FormatVersion3 {
		return n.SaveFileV3(path)
	}
	if n.Version == FormatVersion2 || n.NumOutputBuckets == OutputBuckets {
		return n.SaveFileV2(path)
	}
	buf := make([]byte, ExactFileSize)
	copy(buf[0:8], MagicHeader[:])
	binary.LittleEndian.PutUint32(buf[8:12], FormatVersion)
	binary.LittleEndian.PutUint32(buf[12:16], InputSize)
	binary.LittleEndian.PutUint32(buf[16:20], HiddenSize)
	binary.LittleEndian.PutUint32(buf[20:24], QA)
	binary.LittleEndian.PutUint32(buf[24:28], QB)
	binary.LittleEndian.PutUint32(buf[28:32], Scale)

	offset := HeaderSize
	for f := 0; f < InputSize; f++ {
		for h := 0; h < HiddenSize; h++ {
			binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(n.L1Weights[f][h]))
			offset += 2
		}
	}
	for h := 0; h < HiddenSize; h++ {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(n.L1Biases[h]))
		offset += 2
	}
	for i := 0; i < 2*HiddenSize; i++ {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(n.L2Weights[i]))
		offset += 2
	}
	binary.LittleEndian.PutUint32(buf[offset:offset+4], uint32(n.L2Bias))

	return os.WriteFile(path, buf, 0o644)
}

func (n *Network) SaveFileV2(path string) error {
	buf := make([]byte, ExactFileSizeV2)
	copy(buf[0:8], MagicHeader[:])
	binary.LittleEndian.PutUint32(buf[8:12], FormatVersion2)
	binary.LittleEndian.PutUint32(buf[12:16], InputSize)
	binary.LittleEndian.PutUint32(buf[16:20], HiddenSize)
	binary.LittleEndian.PutUint32(buf[20:24], QA)
	binary.LittleEndian.PutUint32(buf[24:28], QB)
	binary.LittleEndian.PutUint32(buf[28:32], Scale)
	binary.LittleEndian.PutUint32(buf[32:36], OutputBuckets)

	offset := HeaderSizeV2
	for f := 0; f < InputSize; f++ {
		for h := 0; h < HiddenSize; h++ {
			binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(n.L1Weights[f][h]))
			offset += 2
		}
	}
	for h := 0; h < HiddenSize; h++ {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(n.L1Biases[h]))
		offset += 2
	}
	for b := 0; b < OutputBuckets; b++ {
		for i := 0; i < 2*HiddenSize; i++ {
			binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(n.L2BucketWeights[b][i]))
			offset += 2
		}
	}
	for b := 0; b < OutputBuckets; b++ {
		binary.LittleEndian.PutUint32(buf[offset:offset+4], uint32(n.L2BucketBias[b]))
		offset += 4
	}

	return os.WriteFile(path, buf, 0o644)
}

func (n *Network) SaveFileV3(path string) error {
	h := n.effectiveHiddenSize()
	outBuckets := n.NumOutputBuckets
	kingBuckets := n.NumKingBuckets
	expected := ExpectedFileSizeV3(h, outBuckets, kingBuckets)
	buf := make([]byte, expected)
	var flags uint32
	if n.MirrorKing {
		flags |= FlagMirrorKing
	}
	copy(buf[0:8], MagicHeader[:])
	binary.LittleEndian.PutUint32(buf[8:12], FormatVersion3)
	binary.LittleEndian.PutUint32(buf[12:16], InputSize)
	binary.LittleEndian.PutUint32(buf[16:20], uint32(h))
	binary.LittleEndian.PutUint32(buf[20:24], QA)
	binary.LittleEndian.PutUint32(buf[24:28], QB)
	binary.LittleEndian.PutUint32(buf[28:32], Scale)
	binary.LittleEndian.PutUint32(buf[32:36], uint32(outBuckets))
	binary.LittleEndian.PutUint32(buf[36:40], uint32(kingBuckets))
	binary.LittleEndian.PutUint32(buf[40:44], flags)

	offset := HeaderSizeV3
	for _, v := range n.V3L1Weights {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(v))
		offset += 2
	}
	for _, v := range n.V3L1Biases {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(v))
		offset += 2
	}
	for _, v := range n.V3L2Weights {
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(v))
		offset += 2
	}
	for _, v := range n.V3L2Bias {
		binary.LittleEndian.PutUint32(buf[offset:offset+4], uint32(v))
		offset += 4
	}
	return os.WriteFile(path, buf, 0o644)
}

func clampInt16(x int16) int64 {
	if x <= 0 {
		return 0
	}
	if x >= QA {
		return QA
	}
	return int64(x)
}

// RefreshFastL2 updates n.FastL2 after loading or modifying L2 weights.
func (n *Network) RefreshFastL2() {
	if n.Version == FormatVersion3 {
		for _, w := range n.V3L2Weights {
			if w < -128 || w > 127 {
				n.FastL2 = false
				return
			}
		}
		n.FastL2 = len(n.V3L2Weights) > 0
		return
	}
	if n.Version == FormatVersion2 || n.NumOutputBuckets == OutputBuckets {
		for b := 0; b < OutputBuckets; b++ {
			for _, w := range n.L2BucketWeights[b] {
				if w < -128 || w > 127 {
					n.FastL2 = false
					return
				}
			}
		}
		n.FastL2 = true
		return
	}
	for _, w := range n.L2Weights {
		if w < -128 || w > 127 {
			n.FastL2 = false
			return
		}
	}
	n.FastL2 = true
}

// Evaluate returns the static NNUE eval assuming midgame piece count on v2/v3 networks.
// Callers with board state should prefer EvaluateWithPieces for exact output-bucket selection.
func (n *Network) Evaluate(acc *Accumulator, sideToMove uint8) int {
	if n.Version == FormatVersion3 {
		return n.EvaluateWithPieces(acc, sideToMove, 16)
	}
	us := (*[HiddenSize]int16)(acc.Vals[sideToMove][:HiddenSize])
	them := (*[HiddenSize]int16)(acc.Vals[sideToMove^1][:HiddenSize])

	wUs := (*[HiddenSize]int16)(n.L2Weights[:HiddenSize])
	wThem := (*[HiddenSize]int16)(n.L2Weights[HiddenSize:])
	var sum int64
	if n.FastL2 {
		sum = screluDot256Fast(us, wUs) + screluDot256Fast(them, wThem)
	} else {
		sum = screluDot256(us, wUs) + screluDot256(them, wThem)
	}

	eval := (((sum / QA) + int64(n.L2Bias)) * Scale) / (QA * QB)
	return int(eval)
}

func (n *Network) EvaluateWithPieces(acc *Accumulator, sideToMove uint8, pieceCount int) int {
	if n.Version == FormatVersion3 {
		h := n.effectiveHiddenSize()
		bucket := OutputBucket(pieceCount, n.NumOutputBuckets)
		base := bucket * 2 * h
		w := n.V3L2Weights
		var sum int64
		if h == MaxHiddenSize {
			wb := w[base : base+2*MaxHiddenSize]
			if n.FastL2 {
				sum = screluDot512Fast(&acc.Vals[sideToMove], (*[MaxHiddenSize]int16)(wb[0:MaxHiddenSize])) +
					screluDot512Fast(&acc.Vals[sideToMove^1], (*[MaxHiddenSize]int16)(wb[MaxHiddenSize:2*MaxHiddenSize]))
			} else {
				sum = screluDot512(&acc.Vals[sideToMove], (*[MaxHiddenSize]int16)(wb[0:MaxHiddenSize])) +
					screluDot512(&acc.Vals[sideToMove^1], (*[MaxHiddenSize]int16)(wb[MaxHiddenSize:2*MaxHiddenSize]))
			}
		} else {
			us := (*[HiddenSize]int16)(acc.Vals[sideToMove][0:HiddenSize])
			them := (*[HiddenSize]int16)(acc.Vals[sideToMove^1][0:HiddenSize])
			wUs := (*[HiddenSize]int16)(w[base : base+HiddenSize])
			wThem := (*[HiddenSize]int16)(w[base+HiddenSize : base+2*HiddenSize])
			if n.FastL2 {
				sum = screluDot256Fast(us, wUs) + screluDot256Fast(them, wThem)
			} else {
				sum = screluDot256(us, wUs) + screluDot256(them, wThem)
			}
		}
		eval := (((sum / QA) + int64(n.V3L2Bias[bucket])) * Scale) / (QA * QB)
		return int(eval)
	}
	if n.NumOutputBuckets <= 1 {
		return n.Evaluate(acc, sideToMove)
	}
	bucket := OutputBucket(pieceCount, n.NumOutputBuckets)
	us := (*[HiddenSize]int16)(acc.Vals[sideToMove][:HiddenSize])
	them := (*[HiddenSize]int16)(acc.Vals[sideToMove^1][:HiddenSize])

	bw := &n.L2BucketWeights[bucket]
	wUs := (*[HiddenSize]int16)(bw[:HiddenSize])
	wThem := (*[HiddenSize]int16)(bw[HiddenSize:])
	var sum int64
	if n.FastL2 {
		sum = screluDot256Fast(us, wUs) + screluDot256Fast(them, wThem)
	} else {
		sum = screluDot256(us, wUs) + screluDot256(them, wThem)
	}

	eval := (((sum / QA) + int64(n.L2BucketBias[bucket])) * Scale) / (QA * QB)
	return int(eval)
}

package core

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

// crcField descreve um CRC refletido: o bit mais alto, one, é o coeficiente de x^0.
type crcField struct {
	polynomial uint64
	one        uint64
	size       int
}

var crcFields = map[string]crcField{
	"crc32":     {polynomial: crc32.IEEE, one: 1 << 31, size: 4},
	"crc32c":    {polynomial: crc32.Castagnoli, one: 1 << 31, size: 4},
	"crc64nvme": {polynomial: nvmePolynomial, one: 1 << 63, size: 8},
}

// CanCombine diz se o checksum do conteúdo inteiro sai dos checksums das partes. Só o CRC permite.
func CanCombine(algorithm string) bool {
	_, isCRC := crcFields[algorithm]
	return isCRC
}

// CombineChecksums calcula o CRC das partes concatenadas sem reler nenhuma: acrescentar n bytes
// multiplica o CRC anterior por x^(8n), e o da parte nova entra por soma.
func CombineChecksums(algorithm string, parts []PartChecksum) ([]byte, error) {
	field, isCRC := crcFields[algorithm]
	if !isCRC {
		return nil, fmt.Errorf("checksum %q não se combina", algorithm)
	}
	combined := uint64(0)
	for _, part := range parts {
		if len(part.Sum) != field.size {
			return nil, fmt.Errorf("checksum %s de parte com %d bytes", algorithm, len(part.Sum))
		}
		wide := make([]byte, 8)
		copy(wide[8-field.size:], part.Sum)
		combined = field.multiply(combined, field.shift(part.Size)) ^ binary.BigEndian.Uint64(wide)
	}
	return binary.BigEndian.AppendUint64(nil, combined)[8-field.size:], nil
}

// shift devolve x^(8*length) módulo o polinômio, por quadrados sucessivos.
func (f crcField) shift(length int64) uint64 {
	result, power := f.one, f.one>>8
	for ; length > 0; length >>= 1 {
		if length&1 == 1 {
			result = f.multiply(result, power)
		}
		power = f.multiply(power, power)
	}
	return result
}

func (f crcField) multiply(left, right uint64) uint64 {
	product := uint64(0)
	for bit := f.one; bit != 0; bit >>= 1 {
		if left&bit != 0 {
			product ^= right
		}
		isOverflow := right&1 == 1
		right >>= 1
		if isOverflow {
			right ^= f.polynomial
		}
	}
	return product
}

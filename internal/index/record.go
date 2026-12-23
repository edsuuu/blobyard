package index

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
)

type Segment struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// encode grava JSON seguido de CRC-32C: o bbolt não confere as páginas de dados.
func encode(record any) ([]byte, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return nil, fmt.Errorf("codificar registro: %w", err)
	}
	return binary.BigEndian.AppendUint32(raw, crc32.Checksum(raw, castagnoli)), nil
}

func decode(raw []byte, record any) error {
	length := len(raw) - crc32.Size
	if length < 0 || crc32.Checksum(raw[:length], castagnoli) != binary.BigEndian.Uint32(raw[length:]) {
		return fmt.Errorf("%w: CRC não confere", ErrCorruptRecord)
	}
	if err := json.Unmarshal(raw[:length], record); err != nil {
		return fmt.Errorf("%w: %w", ErrCorruptRecord, err)
	}
	return nil
}

// Refs devolve os segmentos de qualquer registro de o/ ou de u/. A coleta de órfãos depende de
// todo registro guardar os seus no campo segs.
func Refs(raw []byte) ([]Segment, error) {
	var record struct {
		Segments []Segment `json:"segs"`
	}
	if err := decode(raw, &record); err != nil {
		return nil, err
	}
	return record.Segments, nil
}

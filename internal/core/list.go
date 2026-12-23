package core

import "strings"

type Entry[T any] struct {
	Key   string
	Value T
	// Next é a posição logo depois desta entrada.
	Next string
}

// SeekFunc devolve a primeira entrada cuja posição é maior ou igual a from, em ordem de bytes.
type SeekFunc[T any] func(from string) (Entry[T], bool, error)

type Query struct {
	Prefix    string
	Delimiter string
	// After é a chave ou o prefixo comum onde a página anterior parou; um prefixo igual não se repete.
	After string
	// From é a posição onde começar, já depois de After.
	From  string
	Limit int
}

type Listing[T any] struct {
	Entries  []Entry[T]
	Prefixes []string
	// Last é a última chave ou o último prefixo da página.
	Last        string
	IsTruncated bool
}

// List salta de um prefixo comum para o seguinte sem visitar as chaves de dentro dele. Chaves e
// prefixos contam juntos para o limite.
func List[T any](seek SeekFunc[T], query Query) (Listing[T], error) {
	listing := Listing[T]{Entries: []Entry[T]{}, Prefixes: []string{}}
	if query.Limit == 0 {
		return listing, nil
	}
	from := max(query.From, query.Prefix)
	for {
		entry, found, err := seek(from)
		if err != nil {
			return Listing[T]{}, err
		}
		if !found || !strings.HasPrefix(entry.Key, query.Prefix) {
			return listing, nil
		}

		common := commonPrefix(entry.Key, query.Prefix, query.Delimiter)
		if common != "" && common == query.After {
			from = afterPrefix(common)
			continue
		}
		if len(listing.Entries)+len(listing.Prefixes) == query.Limit {
			listing.IsTruncated = true
			return listing, nil
		}
		if common != "" {
			listing.Prefixes = append(listing.Prefixes, common)
			listing.Last, from = common, afterPrefix(common)
			continue
		}

		listing.Entries = append(listing.Entries, entry)
		listing.Last, from = entry.Key, entry.Next
	}
}

// commonPrefix devolve vazio quando a chave não entra em nenhum grupo.
func commonPrefix(key, prefix, delimiter string) string {
	group, _, grouped := strings.Cut(key[len(prefix):], delimiter)
	if !grouped || delimiter == "" {
		return ""
	}
	return prefix + group + delimiter
}

// afterPrefix soma um ao último byte. Não há estouro: o prefixo sai de uma chave UTF-8,
// que nunca tem o byte 0xFF.
func afterPrefix(prefix string) string {
	last := len(prefix) - 1
	return prefix[:last] + string([]byte{prefix[last] + 1})
}

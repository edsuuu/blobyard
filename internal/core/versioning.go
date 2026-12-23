package core

// Estados de versionamento de um bucket. Vazio é o bucket que nunca teve versionamento.
const (
	VersioningEnabled   = "Enabled"
	VersioningSuspended = "Suspended"
)

// ReplacesNull diz se a escrita nova toma o lugar da versão "null" da chave. Só com o versionamento
// ligado cada escrita cria uma versão própria.
func ReplacesNull(versioning string) bool {
	return versioning != VersioningEnabled
}

// LeavesMarker diz se um DELETE sem versão grava um marcador de exclusão em vez de apagar de vez.
func LeavesMarker(versioning string) bool {
	return versioning != ""
}

package s3api

import (
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"time"
)

const (
	xmlNamespace  = "http://s3.amazonaws.com/doc/2006-03-01/"
	xmlTimeLayout = "2006-01-02T15:04:05.000Z"
	maxXMLSize    = 4 << 20
)

type errorResult struct {
	XMLName   xml.Name `xml:"Error"`
	Code      string
	Message   string
	Resource  string
	RequestID string `xml:"RequestId"`
}

type ownerResult struct {
	ID          string
	DisplayName string
}

type bucketResult struct {
	Name         string
	CreationDate string
}

type listBucketsResult struct {
	XMLName   xml.Name `xml:"ListAllMyBucketsResult"`
	Namespace string   `xml:"xmlns,attr"`
	Owner     ownerResult
	Buckets   []bucketResult `xml:"Buckets>Bucket"`
}

type objectResult struct {
	Key          string
	LastModified string
	ETag         string
	Size         int64
	StorageClass string
	Owner        *ownerResult `xml:",omitempty"`
}

type prefixResult struct {
	Prefix string
}

// listResult é o que as três listagens têm em comum.
type listResult struct {
	Namespace      string `xml:"xmlns,attr"`
	Name           string
	Prefix         string
	Delimiter      string `xml:",omitempty"`
	EncodingType   string `xml:",omitempty"`
	MaxKeys        int
	IsTruncated    bool
	CommonPrefixes []prefixResult
}

type listObjectsResult struct {
	XMLName xml.Name `xml:"ListBucketResult"`
	listResult
	Marker     string
	NextMarker string `xml:",omitempty"`
	Contents   []objectResult
}

type listObjectsV2Result struct {
	XMLName xml.Name `xml:"ListBucketResult"`
	listResult
	KeyCount              int
	StartAfter            string `xml:",omitempty"`
	ContinuationToken     string `xml:",omitempty"`
	NextContinuationToken string `xml:",omitempty"`
	Contents              []objectResult
}

type listVersionsResult struct {
	XMLName xml.Name `xml:"ListVersionsResult"`
	listResult
	KeyMarker           string
	VersionIDMarker     string `xml:"VersionIdMarker"`
	NextKeyMarker       string `xml:",omitempty"`
	NextVersionIDMarker string `xml:"NextVersionIdMarker,omitempty"`
	// Entries intercala versões e marcadores; o nome de cada elemento vem do XMLName dele.
	Entries []versionResult
}

type versionResult struct {
	XMLName      xml.Name
	Key          string
	VersionID    string `xml:"VersionId"`
	IsLatest     bool
	LastModified string
	ETag         string `xml:",omitempty"`
	Size         *int64 `xml:",omitempty"`
	StorageClass string `xml:",omitempty"`
	Owner        ownerResult
}

type versioningResult struct {
	XMLName   xml.Name `xml:"VersioningConfiguration"`
	Namespace string   `xml:"xmlns,attr"`
	Status    string   `xml:",omitempty"`
}

type versioningRequest struct {
	Status    string
	MfaDelete string
}

type locationResult struct {
	XMLName   xml.Name `xml:"LocationConstraint"`
	Namespace string   `xml:"xmlns,attr"`
	Region    string   `xml:",chardata"`
}

type granteeResult struct {
	SchemaInstance string `xml:"xmlns:xsi,attr"`
	Type           string `xml:"xsi:type,attr"`
	ownerResult
}

type taggingResult struct {
	XMLName   xml.Name `xml:"Tagging"`
	Namespace string   `xml:"xmlns,attr"`
	TagSet    struct{}
}

type aclResult struct {
	XMLName   xml.Name `xml:"AccessControlPolicy"`
	Namespace string   `xml:"xmlns,attr"`
	Owner     ownerResult
	Grants    []grantResult `xml:"AccessControlList>Grant"`
}

type grantResult struct {
	Grantee    granteeResult
	Permission string
}

type deleteRequest struct {
	Quiet   bool
	Objects []struct {
		Key       string
		VersionID string `xml:"VersionId"`
		// As três abaixo pedem exclusão condicional.
		ETag             string
		LastModifiedTime string
		Size             string
	} `xml:"Object"`
}

type deleteResult struct {
	XMLName   xml.Name `xml:"DeleteResult"`
	Namespace string   `xml:"xmlns,attr"`
	Deleted   []deletedResult
	Errors    []deleteErrorResult `xml:"Error"`
}

type deletedResult struct {
	Key                   string
	VersionID             string `xml:"VersionId,omitempty"`
	DeleteMarker          bool   `xml:",omitempty"`
	DeleteMarkerVersionID string `xml:"DeleteMarkerVersionId,omitempty"`
}

type deleteErrorResult struct {
	Key       string
	VersionID string `xml:"VersionId,omitempty"`
	Code      string
	Message   string
}

// checksumResult aparece nas respostas de cópia e de envio em partes, e no pedido de conclusão.
type checksumResult struct {
	ChecksumCRC32     string `xml:",omitempty"`
	ChecksumCRC32C    string `xml:",omitempty"`
	ChecksumCRC64NVME string `xml:",omitempty"`
	ChecksumSHA1      string `xml:",omitempty"`
	ChecksumSHA256    string `xml:",omitempty"`
}

func checksumsOf(values map[string]string) checksumResult {
	return checksumResult{
		ChecksumCRC32:     values["crc32"],
		ChecksumCRC32C:    values["crc32c"],
		ChecksumCRC64NVME: values["crc64nvme"],
		ChecksumSHA1:      values["sha1"],
		ChecksumSHA256:    values["sha256"],
	}
}

// declared devolve só os que vieram preenchidos.
func (c checksumResult) declared() map[string]string {
	values := map[string]string{
		"crc32":     c.ChecksumCRC32,
		"crc32c":    c.ChecksumCRC32C,
		"crc64nvme": c.ChecksumCRC64NVME,
		"sha1":      c.ChecksumSHA1,
		"sha256":    c.ChecksumSHA256,
	}
	maps.DeleteFunc(values, func(_, value string) bool { return value == "" })
	return values
}

// copyResult responde CopyObject e UploadPartCopy, que só diferem no nome do elemento.
type copyResult struct {
	XMLName      xml.Name
	Namespace    string `xml:"xmlns,attr"`
	LastModified string
	ETag         string
	checksumResult
	ChecksumType string `xml:",omitempty"`
}

type createUploadResult struct {
	XMLName   xml.Name `xml:"InitiateMultipartUploadResult"`
	Namespace string   `xml:"xmlns,attr"`
	Bucket    string
	Key       string
	UploadID  string `xml:"UploadId"`
}

type completeUploadRequest struct {
	Parts []struct {
		PartNumber int
		ETag       string
		checksumResult
	} `xml:"Part"`
}

type completeUploadResult struct {
	XMLName   xml.Name `xml:"CompleteMultipartUploadResult"`
	Namespace string   `xml:"xmlns,attr"`
	Location  string
	Bucket    string
	Key       string
	ETag      string
	checksumResult
	ChecksumType string `xml:",omitempty"`
}

type listPartsResult struct {
	XMLName              xml.Name `xml:"ListPartsResult"`
	Namespace            string   `xml:"xmlns,attr"`
	Bucket               string
	Key                  string
	UploadID             string `xml:"UploadId"`
	Initiator            ownerResult
	Owner                ownerResult
	StorageClass         string
	ChecksumAlgorithm    string `xml:",omitempty"`
	ChecksumType         string `xml:",omitempty"`
	PartNumberMarker     int
	NextPartNumberMarker int `xml:",omitempty"`
	MaxParts             int
	IsTruncated          bool
	Parts                []partResult `xml:"Part"`
}

type partResult struct {
	PartNumber   int
	LastModified string
	ETag         string
	Size         int64
	checksumResult
}

type listUploadsResult struct {
	XMLName            xml.Name `xml:"ListMultipartUploadsResult"`
	Namespace          string   `xml:"xmlns,attr"`
	Bucket             string
	Prefix             string
	Delimiter          string `xml:",omitempty"`
	EncodingType       string `xml:",omitempty"`
	KeyMarker          string
	UploadIDMarker     string `xml:"UploadIdMarker"`
	NextKeyMarker      string `xml:",omitempty"`
	NextUploadIDMarker string `xml:"NextUploadIdMarker,omitempty"`
	MaxUploads         int
	IsTruncated        bool
	Uploads            []uploadResult `xml:"Upload"`
	CommonPrefixes     []prefixResult
}

type uploadResult struct {
	Key               string
	UploadID          string `xml:"UploadId"`
	Initiator         ownerResult
	Owner             ownerResult
	StorageClass      string
	Initiated         string
	ChecksumAlgorithm string `xml:",omitempty"`
	ChecksumType      string `xml:",omitempty"`
}

type createBucketRequest struct {
	LocationConstraint string
}

func xmlTime(moment time.Time) string {
	return moment.UTC().Format(xmlTimeLayout)
}

func writeXML(w http.ResponseWriter, status int, document any) {
	raw, err := xml.Marshal(document)
	if err != nil {
		slog.Error("resposta XML não pôde ser montada", "erro", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	if _, err := io.WriteString(w, xml.Header+string(raw)); err != nil {
		slog.Debug("cliente sumiu antes da resposta", "erro", err)
	}
}

func readXML(c *call, document any) error {
	body, err := c.openPayload()
	if err != nil {
		return err
	}
	if body.size > maxXMLSize {
		return errEntityTooLarge
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if _, err := body.verify(); err != nil {
		return err
	}
	if err := xml.Unmarshal(raw, document); err != nil {
		return errors.Join(errMalformedXML, err)
	}
	return nil
}

package s3api

import "net/http"

// getACL devolve sempre a mesma ACL privada: no blobyard tudo é privado, e x-amz-acl é ignorado.
func (s *Server) getACL(w http.ResponseWriter, c *call) error {
	if err := s.requireExisting(w, c); err != nil {
		return err
	}
	grantee := granteeResult{SchemaInstance: "http://www.w3.org/2001/XMLSchema-instance", Type: "CanonicalUser", ownerResult: owner}
	writeXML(w, http.StatusOK, aclResult{
		Namespace: xmlNamespace,
		Owner:     owner,
		Grants:    []grantResult{{Grantee: grantee, Permission: "FULL_CONTROL"}},
	})
	return nil
}

// getTagging devolve sempre a lista vazia: o blobyard recusa gravar tags, então nenhum objeto tem. O
// AWS CLI v2 consulta as tags antes de copiar entre buckets em partes.
func (s *Server) getTagging(w http.ResponseWriter, c *call) error {
	if err := s.requireExisting(w, c); err != nil {
		return err
	}
	writeXML(w, http.StatusOK, taggingResult{Namespace: xmlNamespace})
	return nil
}

// requireExisting confere que o bucket ou o objeto existe.
func (s *Server) requireExisting(w http.ResponseWriter, c *call) error {
	if c.key == "" {
		_, err := s.store.Bucket(c.bucket)
		return err
	}
	versionID, err := c.versionID()
	if err != nil {
		return err
	}
	version, err := s.store.Head(c.bucket, c.key, versionID)
	if err != nil {
		return err
	}
	if version.Marker {
		return refuseMarker(w.Header(), version, versionID)
	}
	return nil
}

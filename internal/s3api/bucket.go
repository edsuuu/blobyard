package s3api

import (
	"errors"
	"net/http"

	"github.com/edsuuu/blobyard/internal/auth"
	"github.com/edsuuu/blobyard/internal/core"
)

const ownerName = "blobyard"

func (s *Server) listBuckets(w http.ResponseWriter, c *call) error {
	buckets, err := s.store.Buckets()
	if err != nil {
		return err
	}
	result := listBucketsResult{Namespace: xmlNamespace, Owner: owner}
	for _, bucket := range buckets {
		err := s.auth.Authorize(c.accessKey, bucket.Name, auth.Read)
		if errors.Is(err, auth.ErrDenied) {
			continue
		}
		if err != nil {
			return err
		}
		result.Buckets = append(result.Buckets, bucketResult{Name: bucket.Name, CreationDate: xmlTime(bucket.Created)})
	}
	writeXML(w, http.StatusOK, result)
	return nil
}

func (s *Server) createBucket(w http.ResponseWriter, c *call) error {
	if c.Body != http.NoBody {
		var request createBucketRequest
		if err := readXML(c, &request); err != nil {
			return err
		}
		if request.LocationConstraint != "" && request.LocationConstraint != s.region {
			return errInvalidArgument.withMessage("Este servidor só tem a região " + s.region + ".")
		}
	}
	if err := s.store.CreateBucket(c.bucket); err != nil {
		return err
	}
	w.Header().Set("Location", "/"+c.bucket)
	return nil
}

func (s *Server) headBucket(w http.ResponseWriter, c *call) error {
	if _, err := s.store.Bucket(c.bucket); err != nil {
		return err
	}
	w.Header().Set("X-Amz-Bucket-Region", s.region)
	return nil
}

func (s *Server) deleteBucket(w http.ResponseWriter, c *call) error {
	if err := s.store.DeleteBucket(c.bucket); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) getVersioning(w http.ResponseWriter, c *call) error {
	bucket, err := s.store.Bucket(c.bucket)
	if err != nil {
		return err
	}
	writeXML(w, http.StatusOK, versioningResult{Namespace: xmlNamespace, Status: bucket.Versioning})
	return nil
}

func (s *Server) putVersioning(w http.ResponseWriter, c *call) error {
	var request versioningRequest
	if err := readXML(c, &request); err != nil {
		return err
	}
	if request.MfaDelete == "Enabled" {
		return errNotImplemented.withMessage("O blobyard não oferece MFA Delete.")
	}
	if request.Status != core.VersioningEnabled && request.Status != core.VersioningSuspended {
		return errMalformedXML.withMessage("Status tem de ser Enabled ou Suspended.")
	}
	return s.store.SetVersioning(c.bucket, request.Status)
}

// getLocation devolve vazio em us-east-1, como a AWS.
func (s *Server) getLocation(w http.ResponseWriter, c *call) error {
	if _, err := s.store.Bucket(c.bucket); err != nil {
		return err
	}
	location := s.region
	if location == "us-east-1" {
		location = ""
	}
	writeXML(w, http.StatusOK, locationResult{Namespace: xmlNamespace, Region: location})
	return nil
}

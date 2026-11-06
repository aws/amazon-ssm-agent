// Copyright 2026 Amazon.com, Inc. or its affiliates. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License"). You may not
// use this file except in compliance with the License. A copy of the
// License is located at
//
// http://aws.amazon.com/apache2.0/
//
// or in the "license" file accompanying this file. This file is distributed
// on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND,
// either express or implied. See the License for the specific language governing
// permissions and limitations under the License.

package s3util

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	"github.com/aws/amazon-ssm-agent/agent/context"
	contextmocks "github.com/aws/amazon-ssm-agent/agent/mocks/context"
	logmocks "github.com/aws/amazon-ssm-agent/agent/mocks/log"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	s3manager "github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type uploadRequest struct {
	crc32   string // X-Amz-Checksum-Crc32 header sent
	bodyCRC string // CRC32 of the body received
}

// uploadThroughStubS3 runs S3Upload on a file of the given size against a
// loopback S3 stub and returns the PutObject and UploadPart requests it got
// and the checksum algorithm CreateMultipartUpload declared.
// The stub is plain HTTP, so the SDK sends the checksum as a header; the
// HTTPS trailer path is covered by live tests.
func uploadThroughStubS3(t *testing.T, size int) (puts, parts []uploadRequest, startAlgorithm string) {
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sum := binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(body))
		req := uploadRequest{crc32: r.Header.Get("X-Amz-Checksum-Crc32"), bodyCRC: base64.StdEncoding.EncodeToString(sum)}
		query := r.URL.Query()
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && query.Has("encryption"):
			io.WriteString(w, `<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>`)
		case r.Method == http.MethodPost && query.Has("uploads"):
			startAlgorithm = r.Header.Get("X-Amz-Checksum-Algorithm")
			io.WriteString(w, `<InitiateMultipartUploadResult><UploadId>upload-1</UploadId></InitiateMultipartUploadResult>`)
		case r.Method == http.MethodPost && query.Has("uploadId"):
			io.WriteString(w, `<CompleteMultipartUploadResult><ETag>"etag"</ETag></CompleteMultipartUploadResult>`)
		case r.Method == http.MethodPut && query.Has("partNumber"):
			w.Header().Set("ETag", `"etag"`)
			parts = append(parts, req)
		case r.Method == http.MethodPut:
			puts = append(puts, req)
		}
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "session.log")
	require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte("a"), size), 0600))

	origRegion, origEndpoint, origFallback, origHTTP, origConfig := getBucketRegionFromSignedHeadBucketRequestFunc, getS3Endpoint, getFallbackS3EndpointFunc, getHttpProvider, makeAwsConfig
	t.Cleanup(func() {
		getBucketRegionFromSignedHeadBucketRequestFunc, getS3Endpoint, getFallbackS3EndpointFunc, getHttpProvider, makeAwsConfig = origRegion, origEndpoint, origFallback, origHTTP, origConfig
	})
	setupMockHeadBucketResponse("bucket", "us-east-1", "")
	makeAwsConfig = func(_ context.T, _, region string) aws.Config {
		return aws.Config{Region: region, Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")}
	}
	util, err := NewAmazonS3Util(contextmocks.NewMockDefaultWithConfig(appconfig.SsmagentConfig{S3: appconfig.S3Cfg{Endpoint: server.URL}}), "bucket")
	require.NoError(t, err)
	require.NoError(t, util.S3Upload(logmocks.NewMockLog(), "bucket", "key", path))
	return puts, parts, startAlgorithm
}

func TestS3Upload_SmallFileSendsPutObjectWithCRC32(t *testing.T) {
	puts, _, _ := uploadThroughStubS3(t, 1024)

	require.Len(t, puts, 1)
	assert.Equal(t, puts[0].bodyCRC, puts[0].crc32)
}

func TestS3Upload_LargeFileUsesCRC32OnStartAndParts(t *testing.T) {
	_, parts, startAlgorithm := uploadThroughStubS3(t, int(s3manager.DefaultUploadPartSize)+1024)

	assert.Equal(t, "CRC32", startAlgorithm)
	require.Len(t, parts, 2)
	for _, part := range parts {
		assert.Equal(t, part.bodyCRC, part.crc32)
	}
}

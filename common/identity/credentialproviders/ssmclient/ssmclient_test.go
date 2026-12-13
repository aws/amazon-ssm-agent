package ssmclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	"github.com/aws/amazon-ssm-agent/agent/mocks/log"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestSSMClient_AppConfigLoad_NoEndpointInConfig_Success(t *testing.T) {
	loadAppConfig = func(reload bool) (appconfig.SsmagentConfig, error) {
		return appconfig.SsmagentConfig{
			Agent: appconfig.AgentInfo{
				Name:    "amazon-ssm-agent-test",
				Version: "3.0.0.0",
			},
		}, nil
	}
	logger := log.NewMockLog()
	credentialsProvider := credentials.StaticCredentialsProvider{}
	region := "us-east-1"
	defaultSsmEndpoint := "ssm.com.test"
	ssmClient := NewV4ServiceWithCreds(logger, credentialsProvider, region, defaultSsmEndpoint).(*ssm.Client)
	ssmClientOptions := ssmClient.Options()
	assert.Equal(t, "https://"+defaultSsmEndpoint, *ssmClientOptions.BaseEndpoint, "Endpoint mismatch")
	assert.Equal(t, credentialsProvider, ssmClientOptions.Credentials, "credential mismatch")
	assert.Equal(t, region, ssmClientOptions.Region, "region mismatch")
}

func TestSSMClient_AppConfigLoad_EndpointInConfig_Success(t *testing.T) {
	ssmEndpoint := "ssm.com.test.main"
	// NewV4ServiceWithCreds now normalizes scheme-less appconfig overrides so
	// SDK v2's URI validator accepts them (v1's endpoints.AddScheme used to do
	// this automatically). Expect the normalized form.
	expectedEndpoint := "https://" + ssmEndpoint
	loadAppConfig = func(reload bool) (appconfig.SsmagentConfig, error) {
		return appconfig.SsmagentConfig{
			Agent: appconfig.AgentInfo{
				Name:    "amazon-ssm-agent-test",
				Version: "3.0.0.0",
			},
			Ssm: appconfig.SsmCfg{Endpoint: ssmEndpoint},
		}, nil
	}
	logger := log.NewMockLog()
	credentialsProvider := credentials.StaticCredentialsProvider{}
	region := "us-east-1"
	defaultSsmEndpoint := "ssm.com.test"
	ssmClient := NewV4ServiceWithCreds(logger, credentialsProvider, region, defaultSsmEndpoint).(*ssm.Client)
	ssmClientOptions := ssmClient.Options()
	assert.Equal(t, expectedEndpoint, *ssmClientOptions.BaseEndpoint, "Endpoint mismatch")
	assert.Equal(t, credentialsProvider, ssmClientOptions.Credentials, "credential mismatch")
	assert.Equal(t, region, ssmClientOptions.Region, "region mismatch")
}

func TestSSMClient_AppConfigLoadErrorWithEmptyConfig_Success(t *testing.T) {
	loadAppConfig = func(reload bool) (appconfig.SsmagentConfig, error) {
		return appconfig.SsmagentConfig{}, fmt.Errorf("test")
	}
	logger := log.NewMockLog()
	credentialsProvider := credentials.StaticCredentialsProvider{}
	region := "us-east-1"
	defaultSsmEndpoint := "ssm.com.test"
	ssmClient := NewV4ServiceWithCreds(logger, credentialsProvider, region, defaultSsmEndpoint).(*ssm.Client)
	ssmClientOptions := ssmClient.Options()
	logger.AssertCalled(t, "Warnf", "Error while loading app config. Err: %v", mock.Anything)
	assert.Equal(t, "https://"+defaultSsmEndpoint, *ssmClientOptions.BaseEndpoint, "Endpoint mismatch")
	assert.Equal(t, credentialsProvider, ssmClientOptions.Credentials, "credential mismatch")
	assert.Equal(t, region, ssmClientOptions.Region, "region mismatch")
}

// userAgentRecorder is a stub HTTP client that keeps the User-Agent header values of the last request.
type userAgentRecorder struct{ values []string }

func (r *userAgentRecorder) Do(req *http.Request) (*http.Response, error) {
	r.values = req.Header.Values("User-Agent")
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

func sentUserAgent(t *testing.T) []string {
	recorder := &userAgentRecorder{}
	credentialsProvider := credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "secret", "")
	ssmClient := NewV4ServiceWithCreds(log.NewMockLog(), credentialsProvider, "us-east-1", "ssm.com.test")
	_, err := ssmClient.UpdateInstanceInformation(context.TODO(),
		&ssm.UpdateInstanceInformationInput{InstanceId: aws.String("i-0123456789abcdef0")},
		func(o *ssm.Options) { o.HTTPClient = recorder })
	assert.NoError(t, err)
	return recorder.values
}

func TestSSMClient_UserAgent_HasAgentNameAndVersion(t *testing.T) {
	loadAppConfig = func(reload bool) (appconfig.SsmagentConfig, error) {
		return appconfig.SsmagentConfig{
			Agent: appconfig.AgentInfo{
				Name:    "amazon-ssm-agent-test",
				Version: "3.0.0.0",
			},
		}, nil
	}
	// net/http sends only the first User-Agent value, so the agent token must be in a single value.
	userAgent := sentUserAgent(t)
	if assert.Len(t, userAgent, 1, "expected a single User-Agent header value") {
		assert.Contains(t, strings.Fields(userAgent[0]), "amazon-ssm-agent-test/3.0.0.0")
	}
}

func TestSSMClient_UserAgent_EmptyAgentName_NoEmptyToken(t *testing.T) {
	loadAppConfig = func(reload bool) (appconfig.SsmagentConfig, error) {
		return appconfig.SsmagentConfig{}, fmt.Errorf("test")
	}
	userAgent := sentUserAgent(t)
	if assert.Len(t, userAgent, 1, "expected a single User-Agent header value") {
		assert.NotContains(t, strings.Fields(userAgent[0]), "/")
	}
}

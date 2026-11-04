// Copyright 2016 Amazon.com, Inc. or its affiliates. All Rights Reserved.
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

package appconfig

import (
	"bytes"
	"fmt"
	"io/ioutil"
	"log"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

// getStringValue Tests

type GetStringValueTest struct {
	Input        string
	DefaultValue string
	Output       string
}

var getStringValueTests = []GetStringValueTest{
	{"", "test", "test"},
	{"val", "test", "val"},
}

func TestGetStringValue(t *testing.T) {
	for _, test := range getStringValueTests {
		output := getStringValue(test.Input, test.DefaultValue)
		assert.Equal(t, test.Output, output)
	}
}

// getNumericValue Tests

type GetNumericValueTest struct {
	Input        int
	MinValue     int
	MaxValue     int
	DefaultValue int
	Output       int
}

var getNumericValueTests = []GetNumericValueTest{
	{0, 10, 100, 50, 50},   // empty
	{1, 10, 100, 50, 50},   // less than min
	{200, 10, 100, 50, 50}, // greater than max
	{20, 10, 100, 50, 20},  // within range
}

func TestGetNumericValue(t *testing.T) {
	for _, test := range getNumericValueTests {
		output := getNumericValue(test.Input, test.MinValue, test.MaxValue, test.DefaultValue)
		assert.Equal(t, test.Output, output)
	}
}

// Validate invalid values for json
func TestInvalidJsonVal(t *testing.T) {
	path, _ := os.Getwd()
	sampleJsonPath := filepath.Join(path, "sample-app-config.json")

	originalFunc := retrieveAppConfigPath
	defer func() {
		os.Remove(sampleJsonPath)
		retrieveAppConfigPath = originalFunc
	}()

	tempJson := []byte(`{ "Ssm": { "SessionLogsRetentionDurationHours" : "hello", CustomInventoryDefaultLocation: 2 } }`)
	if err := ioutil.WriteFile(sampleJsonPath, tempJson, ReadWriteAccess); err != nil {
		return
	}

	retrieveAppConfigPath = func() (string, error) {
		return sampleJsonPath, nil
	}
	outputJsonConfig, err := Config(true)

	assert.Equal(t, outputJsonConfig.Ssm.CustomInventoryDefaultLocation, DefaultCustomInventoryFolder)
	assert.Equal(t, outputJsonConfig.Ssm.SessionLogsRetentionDurationHours, DefaultSessionLogsRetentionDurationHours)
	assert.NotNil(t, err)
}

// getNumeric64Value Tests

type GetNumeric64ValueTest struct {
	Input        int64
	MinValue     int64
	MaxValue     int64
	DefaultValue int64
	Output       int64
}

var getNumeric64ValueTests = []GetNumeric64ValueTest{
	{0, 10, 100000000000000000, 50, 50},                                // empty
	{1, 10, 100000000000000000, 50, 50},                                // less than min
	{200000000000000000, 10, 100000000000000000, 50, 50},               // greater than max
	{30000000000000000, 10, 100000000000000000, 50, 30000000000000000}, // within range
}

func TestGetNumeric64Value(t *testing.T) {
	for _, test := range getNumeric64ValueTests {
		output := getNumeric64Value(test.Input, test.MinValue, test.MaxValue, test.DefaultValue)
		assert.Equal(t, test.Output, output)
	}
}

func TestDefaultValue_HibernationMaxBackoffIntervalMinutes(t *testing.T) {
	agentConfig := DefaultConfig()
	assert.Equal(t, agentConfig.Ssm.HibernationMaxBackoffIntervalMinutes, DefaultHibernationMaxBackoffIntervalMinutes)
}

func TestDefaultValue_SessionHandshakeTimeoutSeconds(t *testing.T) {
	agentConfig := DefaultConfig()
	assert.Equal(t, agentConfig.Ssm.SessionHandshakeTimeoutSeconds, DefaultSessionHandshakeTimeoutSeconds)
}

func TestParserNormalisesNegativeDialTimeouts(t *testing.T) {
	control := func(c *SsmagentConfig) *int64 { return &c.Mgs.ControlChannelDialTimeoutMillis }
	data := func(c *SsmagentConfig) *int64 { return &c.Mgs.DataChannelDialTimeoutMillis }
	dataWithControl90s := func(c *SsmagentConfig) *int64 {
		c.Mgs.ControlChannelDialTimeoutMillis = 90000
		return &c.Mgs.DataChannelDialTimeoutMillis
	}
	for _, tc := range []struct {
		key      string
		field    func(*SsmagentConfig) *int64
		in, want int64
		logs     string // expected reset line; "" means no line
	}{
		{"ControlChannelDialTimeoutMillis", control, -5, DefaultControlChannelDialTimeoutMillis, "=-5 is negative, using default 20000"},
		{"ControlChannelDialTimeoutMillis", control, 0, 0, ""},
		{"ControlChannelDialTimeoutMillis", control, 9000, 9000, ""},
		{"DataChannelDialTimeoutMillis", data, -2, unsetDataChannelDialTimeoutMillis, "=-2 is negative, using the default 60000"}, // just below unset
		{"DataChannelDialTimeoutMillis", dataWithControl90s, -3, unsetDataChannelDialTimeoutMillis, "=-3 is negative, using the default 90000"},
		{"DataChannelDialTimeoutMillis", data, unsetDataChannelDialTimeoutMillis, unsetDataChannelDialTimeoutMillis, ""},
		{"DataChannelDialTimeoutMillis", data, 0, 0, ""},
		{"DataChannelDialTimeoutMillis", data, 9000, 9000, ""},
	} {
		var logged bytes.Buffer
		previous := log.Writer()
		log.SetOutput(&logged)
		config := DefaultConfig()
		*tc.field(&config) = tc.in

		parser(&config)

		log.SetOutput(previous)
		assert.Equal(t, tc.want, *tc.field(&config), "%s=%d", tc.key, tc.in)
		if tc.logs == "" {
			assert.NotContains(t, logged.String(), "is negative", "%s=%d logs only when reset", tc.key, tc.in)
		} else {
			assert.Contains(t, logged.String(), "Mgs."+tc.key+tc.logs, "%s=%d names the value it uses", tc.key, tc.in)
		}
	}
}

func TestDataChannelDialTimeoutDerivesFromControl(t *testing.T) {
	assert.Equal(t, int64(60000), DataChannelDialTimeoutMillis(DefaultConfig().Mgs), "60s with no config file")
	controlOnly := DefaultConfig()
	controlOnly.Mgs.ControlChannelDialTimeoutMillis = 90000
	assert.Equal(t, int64(90000), DataChannelDialTimeoutMillis(controlOnly.Mgs), "an untouched data key follows control")
	for _, tc := range []struct {
		name                string
		control, data, want int64
	}{
		{"defaults", DefaultControlChannelDialTimeoutMillis, unsetDataChannelDialTimeoutMillis, 60000},
		{"larger control limit", 90000, unsetDataChannelDialTimeoutMillis, 90000},
		{"control unbounded", 0, unsetDataChannelDialTimeoutMillis, 0},
		{"data unbounded", DefaultControlChannelDialTimeoutMillis, 0, 0},
		{"data set below control", 90000, 30000, 30000},
		{"negative data parsed as unset", DefaultControlChannelDialTimeoutMillis, -5, 60000},
	} {
		config := DefaultConfig()
		config.Mgs.ControlChannelDialTimeoutMillis = tc.control
		config.Mgs.DataChannelDialTimeoutMillis = tc.data
		parser(&config)

		assert.Equal(t, tc.want, DataChannelDialTimeoutMillis(config.Mgs), tc.name)
	}
}

func TestIdentityConsumptionOrder_InvalidConsumptionOrderValue(t *testing.T) {
	agentConfig := DefaultConfig()
	agentConfig.Identity.ConsumptionOrder = []string{"EC2", "InvalidValue"}
	parser(&agentConfig)

	assert.Contains(t, agentConfig.Identity.ConsumptionOrder, "EC2")
	assert.NotContains(t, agentConfig.Identity.ConsumptionOrder, "InvalidValue")
	assert.Equal(t, 1, len(agentConfig.Identity.ConsumptionOrder))
}

func TestIdentityConsumptionOrder_TwoInvalidConsumptionOrderValue(t *testing.T) {
	agentConfig := DefaultConfig()
	agentConfig.Identity.ConsumptionOrder = []string{"AnotherInvalidValue", "InvalidValue"}
	parser(&agentConfig)

	assert.NotContains(t, agentConfig.Identity.ConsumptionOrder, "AnotherInvalidValue")
	assert.NotContains(t, agentConfig.Identity.ConsumptionOrder, "InvalidValue")

	// Expect ConsumptionOrder to change to default consumption order
	for _, identityType := range DefaultIdentityConsumptionOrder {
		assert.Contains(t, agentConfig.Identity.ConsumptionOrder, identityType)
	}
	assert.Equal(t, len(DefaultIdentityConsumptionOrder), len(agentConfig.Identity.ConsumptionOrder))
}

func TestIdentityCredentialsValue_InvalidCredentialsProviderToDefault(t *testing.T) {
	agentConfig := DefaultConfig()

	agentConfig.Identity.CustomIdentities = append(agentConfig.Identity.CustomIdentities, &CustomIdentity{
		CredentialsProvider: "InvalidProvider",
	})
	parser(&agentConfig)
	assert.Equal(t, agentConfig.Identity.CustomIdentities[0].CredentialsProvider, DefaultCustomIdentityCredentialsProvider)

	agentConfig.Identity.CustomIdentities[0].CredentialsProvider = DefaultCustomIdentityCredentialsProvider
	parser(&agentConfig)
	assert.Equal(t, agentConfig.Identity.CustomIdentities[0].CredentialsProvider, DefaultCustomIdentityCredentialsProvider)
}

func TestDefaultValue_CredentialRetryMaxSleepSeconds(t *testing.T) {
	agentConfig := DefaultConfig()
	assert.Equal(t, agentConfig.Ssm.CredentialRetryMaxSleepSeconds, DefaultCredentialRetryMaxSleepSeconds)
	assert.Equal(t, agentConfig.Ssm.CredentialRetryMaxSleepSeconds, 1800)
}

func TestDefaultValue_EnforceWorkspaceRootOwnership(t *testing.T) {
	agentConfig := DefaultConfig()
	assert.Equal(t, true, agentConfig.Agent.EnforceWorkspaceRootOwnership)
}

func TestCredentialRetryMaxSleepSecondsOverride(t *testing.T) {
	tests := []struct {
		name     string
		input    int
		expected int
	}{
		{"below minimum: 30sec", 30, DefaultCredentialRetryMaxSleepSeconds},
		{"at minimum: 60sec", 60, 60},
		{"within rang 300sec", 300, 300},
		{"within rang 900sec", 900, 900},
		{"at maximum: 1800sec", 1800, 1800},
		{"above maximum", 3600, DefaultCredentialRetryMaxSleepSeconds},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path, _ := os.Getwd()
			sampleJsonPath := filepath.Join(path, "test-credential-retry-config.json")

			originalFunc := retrieveAppConfigPath
			defer func() {
				os.Remove(sampleJsonPath)
				retrieveAppConfigPath = originalFunc
			}()

			tempJson := []byte(fmt.Sprintf(`{ "Ssm": { "CredentialRetryMaxSleepSeconds": %d } }`, test.input))
			if err := ioutil.WriteFile(sampleJsonPath, tempJson, ReadWriteAccess); err != nil {
				return
			}

			retrieveAppConfigPath = func() (string, error) {
				return sampleJsonPath, nil
			}
			outputJsonConfig, _ := Config(true)

			assert.Equal(t, test.expected, outputJsonConfig.Ssm.CredentialRetryMaxSleepSeconds)
		})
	}
}

func TestNormalizeEndpointScheme(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", ""},
		{"   ", ""},
		{"vpce-123.ssm.cn-north-1.vpce.amazonaws.com.cn", "https://vpce-123.ssm.cn-north-1.vpce.amazonaws.com.cn"},
		{" ssm.us-east-1.amazonaws.com ", "https://ssm.us-east-1.amazonaws.com"},
		{"https://ssm.us-east-1.amazonaws.com", "https://ssm.us-east-1.amazonaws.com"},
		{"HTTPS://ssm.us-east-1.amazonaws.com", "HTTPS://ssm.us-east-1.amazonaws.com"},
		{"http://localhost:8080", "http://localhost:8080"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.expected, NormalizeEndpointScheme(tt.input), "input %q", tt.input)
	}
}

func TestParser_NormalizesSsmEndpointOnly(t *testing.T) {
	agentConfig := DefaultConfig()
	agentConfig.Ssm.Endpoint = "vpce-1.ssm.cn-north-1.vpce.amazonaws.com.cn"
	agentConfig.Mds.Endpoint = "vpce-2.ec2messages.cn-north-1.vpce.amazonaws.com.cn"
	agentConfig.Mgs.Endpoint = "vpce-3.ssmmessages.cn-north-1.vpce.amazonaws.com.cn"

	parser(&agentConfig)

	assert.Equal(t, "https://vpce-1.ssm.cn-north-1.vpce.amazonaws.com.cn", agentConfig.Ssm.Endpoint)
	assert.Equal(t, "vpce-2.ec2messages.cn-north-1.vpce.amazonaws.com.cn", agentConfig.Mds.Endpoint)
	assert.Equal(t, "vpce-3.ssmmessages.cn-north-1.vpce.amazonaws.com.cn", agentConfig.Mgs.Endpoint)
}

func TestParser_LeavesEmptySsmEndpointEmpty(t *testing.T) {
	agentConfig := DefaultConfig()

	parser(&agentConfig)

	assert.Empty(t, agentConfig.Ssm.Endpoint)
}

func TestConfig_NormalizesSchemelessEndpointFromFile(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "amazon-ssm-agent.json")
	content := `{"Ssm": {"Endpoint": "vpce-1.ssm.cn-north-1.vpce.amazonaws.com.cn"}}`
	assert.NoError(t, os.WriteFile(configPath, []byte(content), 0600))

	originalPath := retrieveAppConfigPath
	retrieveAppConfigPath = func() (string, error) { return configPath, nil }
	defer func() { retrieveAppConfigPath = originalPath }()

	agentConfig, err := Config(true)

	assert.NoError(t, err)
	assert.Equal(t, "https://vpce-1.ssm.cn-north-1.vpce.amazonaws.com.cn", agentConfig.Ssm.Endpoint)
}

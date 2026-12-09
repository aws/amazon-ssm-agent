// Copyright 2020 Amazon.com, Inc. or its affiliates. All Rights Reserved.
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

// Package messagebus logic to send message and get reply over IPC
package messagebus

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	"github.com/aws/amazon-ssm-agent/agent/log"
	logmocks "github.com/aws/amazon-ssm-agent/agent/mocks/log"
	"github.com/aws/amazon-ssm-agent/common/channel"
	channelmocks "github.com/aws/amazon-ssm-agent/common/channel/mocks"
	identityMock "github.com/aws/amazon-ssm-agent/common/identity/mocks"
	"github.com/aws/amazon-ssm-agent/common/message"
	contextmocks "github.com/aws/amazon-ssm-agent/core/app/context/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
)

var (
	pid        = 1000
	workerType = message.LongRunning
	workerName = "worker-name"
)

type MessageBusTestSuite struct {
	suite.Suite
	mockLog              log.T
	mockHealthChannel    *channelmocks.IChannel
	mockTerminateChannel *channelmocks.IChannel
	mockContext          *contextmocks.ICoreAgentContext
	messageBus           *MessageBus
}

func (suite *MessageBusTestSuite) SetupTest() {
	mockLog := logmocks.NewMockLog()
	suite.mockLog = mockLog
	suite.mockContext = &contextmocks.ICoreAgentContext{}

	suite.mockContext.On("With", mock.Anything).Return(suite.mockContext)
	suite.mockContext.On("Log").Return(mockLog)

	suite.mockHealthChannel = &channelmocks.IChannel{}
	suite.mockTerminateChannel = &channelmocks.IChannel{}
	channels := make(map[message.TopicType]channel.IChannel)
	channels[message.GetWorkerHealthRequest] = suite.mockHealthChannel
	channels[message.TerminateWorkerRequest] = suite.mockTerminateChannel

	suite.messageBus = &MessageBus{
		context:        suite.mockContext,
		surveyChannels: channels,
	}
}

// Execute the test suite
func TestMessageBusTestSuite(t *testing.T) {
	suite.Run(t, new(MessageBusTestSuite))
}

func (suite *MessageBusTestSuite) TestStart_Successful() {
	suite.mockHealthChannel.On("Initialize", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("Listen", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("SetOption", mock.Anything, mock.Anything).Return(nil)
	suite.mockTerminateChannel.On("Initialize", mock.Anything).Return(nil)
	suite.mockTerminateChannel.On("Listen", mock.Anything).Return(nil)
	suite.mockTerminateChannel.On("SetOption", mock.Anything, mock.Anything).Return(nil)

	err := suite.messageBus.Start()

	assert.Nil(suite.T(), err)
	suite.mockHealthChannel.AssertExpectations(suite.T())
	suite.mockTerminateChannel.AssertExpectations(suite.T())
}

func (suite *MessageBusTestSuite) TestStart_Fail() {
	suite.mockHealthChannel.On("Initialize", mock.Anything).Return(errors.New("failed"))

	err := suite.messageBus.Start()

	assert.NotNil(suite.T(), err)
	suite.mockHealthChannel.AssertExpectations(suite.T())
}

func (suite *MessageBusTestSuite) TestStop_Successful() {
	suite.mockHealthChannel.On("Close").Return(nil)
	suite.mockTerminateChannel.On("Close").Return(nil)

	suite.messageBus.Stop()

	suite.mockHealthChannel.AssertExpectations(suite.T())
	suite.mockTerminateChannel.AssertExpectations(suite.T())
}

func (suite *MessageBusTestSuite) TestSendSurveyMessage_Successful() {
	healthResult, _ := message.CreateHealthResult(
		workerName,
		workerType,
		pid)

	resultString, _ := json.Marshal(healthResult)

	suite.mockHealthChannel.On("IsChannelInitialized").Return(true)
	suite.mockHealthChannel.On("Send", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("Recv").Return(resultString, nil).Once()
	suite.mockHealthChannel.On("Recv").Return(nil, errors.New("stop")).Once()

	surveyMsg := &message.Message{
		SchemaVersion: 1,
		Topic:         message.GetWorkerHealthRequest,
	}

	results, err := suite.messageBus.SendSurveyMessage(surveyMsg)

	assert.Nil(suite.T(), err)
	assert.True(suite.T(), len(results) == 1)
	suite.mockHealthChannel.AssertExpectations(suite.T())
	for _, result := range results {
		var payload message.HealthResultPayload
		json.Unmarshal(result.Payload, &payload)
		assert.Equal(suite.T(), payload.SchemaVersion, 1)
		assert.Equal(suite.T(), payload.Name, workerName)
		assert.Equal(suite.T(), payload.WorkerType, workerType)
		assert.Equal(suite.T(), payload.Pid, pid)
	}
}

// With the number of respondents known, the survey returns as soon as they have all answered,
// without another Recv that would block until the survey deadline.
func (suite *MessageBusTestSuite) TestSendSurveyMessageExpecting_ReturnsAfterExpectedResponses() {
	healthResult, _ := message.CreateHealthResult(workerName, workerType, pid)
	resultString, _ := json.Marshal(healthResult)

	suite.mockHealthChannel.On("IsChannelInitialized").Return(true)
	suite.mockHealthChannel.On("Send", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("Recv").Return(resultString, nil).Once()

	surveyMsg := &message.Message{SchemaVersion: 1, Topic: message.GetWorkerHealthRequest}
	results, err := suite.messageBus.SendSurveyMessageExpecting(surveyMsg, 1)

	assert.Nil(suite.T(), err)
	assert.Len(suite.T(), results, 1)
	suite.mockHealthChannel.AssertNumberOfCalls(suite.T(), "Recv", 1)
}

// Fewer responses than expected: keep receiving until the deadline (Recv error), as before.
func (suite *MessageBusTestSuite) TestSendSurveyMessageExpecting_WaitsForDeadlineWhenShort() {
	healthResult, _ := message.CreateHealthResult(workerName, workerType, pid)
	resultString, _ := json.Marshal(healthResult)

	suite.mockHealthChannel.On("IsChannelInitialized").Return(true)
	suite.mockHealthChannel.On("Send", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("Recv").Return(resultString, nil).Once()
	suite.mockHealthChannel.On("Recv").Return(nil, errors.New("deadline")).Once()

	surveyMsg := &message.Message{SchemaVersion: 1, Topic: message.GetWorkerHealthRequest}
	results, err := suite.messageBus.SendSurveyMessageExpecting(surveyMsg, 2)

	assert.Nil(suite.T(), err)
	assert.Len(suite.T(), results, 1)
	suite.mockHealthChannel.AssertNumberOfCalls(suite.T(), "Recv", 2)
}

// expected == 0: send only, no Recv at all.
func (suite *MessageBusTestSuite) TestSendSurveyMessageExpecting_ZeroSendsWithoutWaiting() {
	suite.mockHealthChannel.On("IsChannelInitialized").Return(true)
	suite.mockHealthChannel.On("Send", mock.Anything).Return(nil)

	surveyMsg := &message.Message{SchemaVersion: 1, Topic: message.GetWorkerHealthRequest}
	results, err := suite.messageBus.SendSurveyMessageExpecting(surveyMsg, 0)

	assert.Nil(suite.T(), err)
	assert.Empty(suite.T(), results)
	suite.mockHealthChannel.AssertNotCalled(suite.T(), "Recv")
}

func (suite *MessageBusTestSuite) TestSendSurveyMessage_Fail() {
	resultString := "can not deserialize"

	suite.mockHealthChannel.On("IsChannelInitialized").Return(true)
	suite.mockHealthChannel.On("Send", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("Recv").Return([]byte(resultString), nil).Once()
	suite.mockHealthChannel.On("Recv").Return(nil, errors.New("stop")).Once()

	surveyMsg := &message.Message{
		SchemaVersion: 1,
		Topic:         message.GetWorkerHealthRequest,
	}

	results, err := suite.messageBus.SendSurveyMessage(surveyMsg)

	assert.Nil(suite.T(), err)
	assert.True(suite.T(), len(results) == 0)
	suite.mockHealthChannel.AssertExpectations(suite.T())

	surveyMsg.Topic = message.GetWorkerHealthResult
	_, err = suite.messageBus.SendSurveyMessage(surveyMsg)
	assert.EqualError(suite.T(), err, "unsupported topic: GetWorkerHealthResult")

	channels := make(map[message.TopicType]channel.IChannel)

	mockContext := &contextmocks.ICoreAgentContext{}
	mockContext.On("With", mock.Anything).Return(mockContext)
	mockLog := logmocks.NewMockLog()
	mockContext.On("Log").Return(mockLog)

	messageBusLocal := &MessageBus{
		context:        mockContext,
		surveyChannels: channels,
	}
	surveyMsg.Topic = message.GetWorkerHealthRequest
	messageBusLocal.SendSurveyMessage(surveyMsg)
	suite.mockHealthChannel.AssertExpectations(suite.T())
}

func (suite *MessageBusTestSuite) TestNewMessageBus_Successful() {
	agentIdentity := &identityMock.IAgentIdentity{}
	suite.mockContext.On("Identity").Return(agentIdentity)
	suite.mockContext.On("AppConfig").Return(&appconfig.SsmagentConfig{Agent: appconfig.AgentInfo{}})
	messageBus := NewMessageBus(suite.mockContext)
	assert.NotNil(suite.T(), messageBus)
	assert.Equal(suite.T(), messageBus.context, suite.mockContext)
	suite.mockContext.AssertExpectations(suite.T())
}

func (suite *MessageBusTestSuite) TestStart_Listen_Fail() {
	mockedError := "mocked error"
	suite.mockHealthChannel.On("Initialize", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("Listen", mock.Anything).Return(errors.New(mockedError))
	err := suite.messageBus.Start()
	assert.NotNil(suite.T(), err)
	suite.mockHealthChannel.AssertExpectations(suite.T())
}

func (suite *MessageBusTestSuite) Test_StartSetToption_Fail() {
	mockedError := "mocked error"
	suite.mockHealthChannel.On("Initialize", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("Listen", mock.Anything).Return(nil)
	suite.mockHealthChannel.On("SetOption", mock.Anything, mock.Anything).Return(nil)
	suite.mockTerminateChannel.On("Initialize", mock.Anything).Return(nil)
	suite.mockTerminateChannel.On("Listen", mock.Anything).Return(nil)
	suite.mockTerminateChannel.On("SetOption", mock.Anything, mock.Anything).Return(errors.New(mockedError))
	err := suite.messageBus.Start()
	assert.NotNil(suite.T(), err)
	suite.mockHealthChannel.AssertExpectations(suite.T())
	suite.mockTerminateChannel.AssertExpectations(suite.T())
	assert.EqualError(suite.T(), err, "failed to start termination channel: setOption(): "+mockedError)
}

func (suite *MessageBusTestSuite) TestCreateMessageChannelWithRetry_Fail() {
	err := suite.messageBus.createMessageChannelWithRetry(message.GetWorkerHealthResult)
	assert.NotNil(suite.T(), err)
}
func (suite *MessageBusTestSuite) TestStop_Faill() {
	mockedError := "mocked error"
	suite.mockHealthChannel.On("Close").Return(nil)
	suite.mockTerminateChannel.On("Close").Return(errors.New(mockedError))
	suite.messageBus.Stop()
	suite.mockHealthChannel.AssertExpectations(suite.T())
	suite.mockTerminateChannel.AssertExpectations(suite.T())
}

// PrepareShutdownRequest must be an accepted survey topic -- core sends it from the SCM
// preshutdown handler. Before this topic existed SendSurveyMessage rejected anything other than
// health/terminate, so this asserts the allowlist was actually widened.
func (suite *MessageBusTestSuite) TestSendSurveyMessage_PrepareShutdownTopicAccepted() {
	prepareChannel := &channelmocks.IChannel{}
	prepareChannel.On("IsChannelInitialized").Return(true)
	prepareChannel.On("Send", mock.Anything).Return(nil)
	// One reply, then the survey window closes -- this is how SendSurveyMessage terminates.
	result, _ := message.CreatePrepareShutdownResult(workerName, workerType, pid)
	resultString, _ := json.Marshal(result)
	prepareChannel.On("Recv").Return(resultString, nil).Once()
	prepareChannel.On("Recv").Return(nil, errors.New("survey deadline elapsed"))
	suite.messageBus.surveyChannels[message.PrepareShutdownRequest] = prepareChannel

	results, err := suite.messageBus.SendSurveyMessage(message.CreatePrepareShutdownRequest())

	suite.Assertions.NoError(err, "prepare-shutdown must be an accepted survey topic")
	suite.Assertions.Len(results, 1, "worker acknowledgement must be collected")
	suite.Assertions.Equal(message.PrepareShutdownResult, results[0].Topic)
}

// An unsupported topic must still be rejected, so widening the allowlist did not open it up.
func (suite *MessageBusTestSuite) TestSendSurveyMessage_UnknownTopicStillRejected() {
	_, err := suite.messageBus.SendSurveyMessage(&message.Message{Topic: message.TopicType("NopeRequest")})
	suite.Assertions.Error(err, "unknown topics must remain unsupported")
}

// The preshutdown survey runs on the SCM goroutine inside a window as short as 10s.
// createMessageChannelWithRetry sleeps 5s after each of three attempts, so rebuilding the channel
// here could block ~15s and get the process killed -- and a fresh surveyor has nobody dialed in to
// answer anyway. An uninitialized preshutdown channel must fail fast instead.
func (suite *MessageBusTestSuite) TestSendSurveyMessage_PrepareShutdownUninitializedFailsFast() {
	prepareChannel := &channelmocks.IChannel{}
	prepareChannel.On("IsChannelInitialized").Return(false)
	suite.messageBus.surveyChannels[message.PrepareShutdownRequest] = prepareChannel

	start := time.Now()
	_, err := suite.messageBus.SendSurveyMessage(message.CreatePrepareShutdownRequest())

	suite.Assertions.Error(err)
	suite.Assertions.Less(time.Since(start), time.Second,
		"must not sleep through channel-creation retries during shutdown")
	prepareChannel.AssertNotCalled(suite.T(), "Initialize", mock.Anything)
	prepareChannel.AssertNotCalled(suite.T(), "Listen", mock.Anything)
}

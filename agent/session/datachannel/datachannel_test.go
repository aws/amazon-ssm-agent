// Copyright 2018 Amazon.com, Inc. or its affiliates. All Rights Reserved.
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

// Package datachannel implements data channel which is used to interactively run commands.
package datachannel

import (
	"bytes"
	"encoding/json"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	"github.com/aws/amazon-ssm-agent/agent/context"
	"github.com/aws/amazon-ssm-agent/agent/log"
	contextmocks "github.com/aws/amazon-ssm-agent/agent/mocks/context"
	logmocks "github.com/aws/amazon-ssm-agent/agent/mocks/log"
	taskmocks "github.com/aws/amazon-ssm-agent/agent/mocks/task"
	communicatorMocks "github.com/aws/amazon-ssm-agent/agent/session/communicator/mocks"
	mgsConfig "github.com/aws/amazon-ssm-agent/agent/session/config"
	mgsContracts "github.com/aws/amazon-ssm-agent/agent/session/contracts"
	"github.com/aws/amazon-ssm-agent/agent/session/crypto"
	cryptoMocks "github.com/aws/amazon-ssm-agent/agent/session/crypto/mocks"
	"github.com/aws/amazon-ssm-agent/agent/session/service"
	serviceMock "github.com/aws/amazon-ssm-agent/agent/session/service/mocks"
	"github.com/aws/amazon-ssm-agent/agent/task"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

var (
	mockContext                                = contextmocks.NewMockDefaultWithDefaultConfig()
	mockLog                                    = logmocks.NewMockLog()
	mockService                                = &serviceMock.Service{}
	mockWsChannel                              = &communicatorMocks.IWebSocketChannel{}
	mockCipher                                 = &cryptoMocks.IBlockCipher{}
	mockCancelFlag                             = &taskmocks.MockCancelFlag{}
	clientId                                   = "dd01e56b-ff48-483e-a508-b5f073f31b16"
	createdDate                                = uint64(1503434274948)
	sessionId                                  = "2b196342-d7d4-436e-8f09-3883a1116ac3"
	instanceId                                 = "i-1234"
	messageId                                  = "dd01e56b-ff48-483e-a508-b5f073f31b16"
	kmskey                                     = "key"
	datakey                                    = []byte("datakey")
	token                                      = "token"
	region                                     = "us-east-1"
	signer                                     = v4.NewSigner(func(o *v4.SignerOptions) {})
	onMessageHandler                           = func(input []byte) {}
	payload                                    = []byte("testPayload")
	versionString                              = "1.1.1.1.1"
	streamDataSequenceNumber                   = int64(0)
	expectedSequenceNumber                     = int64(0)
	serializedAgentMessages, streamingMessages = getAgentAndStreamingMessageList(7)
	inputStreamMessageHandler                  = func(log log.T, streamDataMessage mgsContracts.AgentMessage) error {
		return nil
	}
	inputStreamMessageHandlerNotReady = func(log log.T, streamDataMessage mgsContracts.AgentMessage) error {
		return mgsContracts.ErrHandlerNotReady
	}

	sessionTypeRequest = mgsContracts.SessionTypeRequest{SessionType: appconfig.PluginNameStandardStream}
)

func TestInitialize(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.Initialize(
		mockContext,
		mockService,
		sessionId,
		clientId,
		instanceId,
		mgsConfig.RolePublishSubscribe,
		mockCancelFlag,
		inputStreamMessageHandler)

	assert.Equal(t, instanceId, dataChannel.InstanceId)
	assert.Equal(t, sessionId, dataChannel.ChannelId)
	assert.Equal(t, mockService, dataChannel.Service)
	assert.Equal(t, mgsConfig.RolePublishSubscribe, dataChannel.Role)
	assert.True(t, dataChannel.ExpectedSequenceNumber == 0)
	assert.True(t, dataChannel.StreamDataSequenceNumber == 0)
	assert.False(t, dataChannel.Pause)
	assert.NotNil(t, dataChannel.wsChannel)
	assert.NotNil(t, dataChannel.OutgoingMessageBuffer)
	assert.NotNil(t, dataChannel.IncomingMessageBuffer)
	assert.Equal(t, float64(mgsConfig.DefaultRoundTripTime), dataChannel.RoundTripTime)
	assert.Equal(t, float64(mgsConfig.DefaultRoundTripTimeVariation), dataChannel.RoundTripTimeVariation)
	assert.Equal(t, mgsConfig.DefaultTransmissionTimeout, dataChannel.RetransmissionTimeout)
}

func TestSetWebSocket(t *testing.T) {
	dataChannel := getDataChannel()

	createDataChannelOutput := service.CreateDataChannelOutput{TokenValue: &token}
	mockService.On("CreateDataChannel", mock.Anything, mock.Anything, mock.Anything).Return(&createDataChannelOutput, nil)
	mockService.On("GetRegion").Return(region)
	mockService.On("GetV4Signer").Return(signer)
	mockWsChannel.On("Initialize",
		mock.Anything,
		sessionId,
		mgsConfig.DataChannel,
		mgsConfig.RolePublishSubscribe,
		token,
		region,
		signer,
		mock.Anything,
		mock.Anything).Return(nil)

	err := dataChannel.SetWebSocket(mockContext, mockService, sessionId, clientId, onMessageHandler)

	assert.Nil(t, err)
	mockWsChannel.AssertExpectations(t)
	mockService.AssertExpectations(t)
}

func TestCancelTaskOnSessionTermination(t *testing.T) {
	dataChannel := getDataChannel()

	// Using dedicated testMockService as strechr does not have reset mock: https://github.com/stretchr/testify/issues/944
	testMockService := &serviceMock.Service{}
	dataChannel.Service = testMockService
	testMockService.On("CreateDataChannel", mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New(mgsConfig.SessionAlreadyTerminatedError))
	mockCancelFlag.On("Set", task.Canceled).Return()

	onErrorHandler := dataChannel.getWsChannelOnErrorHandler(testMockService, sessionId, clientId, mockLog)
	onErrorHandler(errors.New("Unexpected EOF"))

	testMockService.AssertExpectations(t)
	mockCancelFlag.AssertExpectations(t)
}

func TestNotCancelTaskOnOtherErrors(t *testing.T) {
	dataChannel := getDataChannel()
	testMockService := &serviceMock.Service{}
	dataChannel.Service = testMockService
	testMockService.On("CreateDataChannel", mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("Random Error From Session"))
	// By not having a mockCancelFlag defined, if it is invoked, this test will panic and fail.

	onErrorHandler := dataChannel.getWsChannelOnErrorHandler(testMockService, sessionId, clientId, mockLog)
	onErrorHandler(errors.New("Unexpected EOF"))
	testMockService.AssertExpectations(t)
}

func TestOpenDialsWithTheDataChannelLimit(t *testing.T) {
	for _, tc := range []struct {
		controlMillis, dataMillis int64
		handshake                 time.Duration
	}{
		{7000, -1, 60*time.Second + mgsConfig.WebsocketHandshakeTimeoutOffset}, // unset: derived default
		{7000, 9000, 9*time.Second + mgsConfig.WebsocketHandshakeTimeoutOffset},
		{0, -1, 0}, // unset with an unbounded control channel: no limit
	} {
		config := appconfig.DefaultConfig()
		config.Mgs.ControlChannelDialTimeoutMillis = tc.controlMillis
		config.Mgs.DataChannelDialTimeoutMillis = tc.dataMillis
		dataChannel := getDataChannel()
		dataChannel.context = contextmocks.NewMockDefaultWithConfig(config)
		wsChannel := &communicatorMocks.IWebSocketChannel{}
		dataChannel.wsChannel = wsChannel
		dataLimitDialer := mock.MatchedBy(func(d *websocket.Dialer) bool {
			return d != nil && d.HandshakeTimeout == tc.handshake && (d.NetDialContext != nil) == (tc.handshake > 0)
		})
		wsChannel.On("Open", mock.Anything, dataLimitDialer).Return(nil)
		wsChannel.On("GetChannelToken").Return(token)
		wsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

		// test open (includes SendMessage)
		err := dataChannel.Open(mockLog)

		assert.Nil(t, err, "control=%d data=%d", tc.controlMillis, tc.dataMillis)
		assert.Equal(t, token, dataChannel.wsChannel.GetChannelToken())
		wsChannel.AssertExpectations(t)
	}
}

func TestOpenFailsWhenTheDialFails(t *testing.T) {
	dataChannel := getDataChannel()
	wsChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = wsChannel
	wsChannel.On("Open", mock.Anything, mock.Anything).Return(errors.New("dial timeout"))

	err := dataChannel.Open(mockLog)

	assert.ErrorContains(t, err, "dial timeout")
	wsChannel.AssertNotCalled(t, "SendMessage", mock.Anything, mock.Anything, mock.Anything)
}

func TestReconnect(t *testing.T) {
	dataChannel := getDataChannel()

	mockWsChannel.On("Close", mock.Anything).Return(nil)
	mockWsChannel.On("Open", mock.Anything, mock.Anything).Return(nil)
	mockWsChannel.On("GetChannelToken").Return(token)
	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	// test reconnect
	err := dataChannel.Reconnect(mockLog)

	assert.Nil(t, err)
	assert.Equal(t, token, dataChannel.wsChannel.GetChannelToken())
	mockWsChannel.AssertExpectations(t)
}

func TestClose(t *testing.T) {
	dataChannel := getDataChannel()

	mockWsChannel.On("Close", mock.Anything).Return(nil)

	// test close
	err := dataChannel.Close(mockLog)

	assert.Nil(t, err)
	mockWsChannel.AssertExpectations(t)
}

// test PrepareToCloseChannel
func TestPrepareToCloseChannel(t *testing.T) {
	dataChannel := getDataChannel()
	defer dataChannel.Close(mockLog)

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[1])
	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[2])
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Messages.Len())

	dataChannel.ResendStreamDataMessageScheduler(mockLog)
	dataChannel.PrepareToCloseChannel(mockLog)

	mockWsChannel.AssertExpectations(t)
}

// test WaitForBufferToDrain with empty buffer returns immediately
func TestWaitForBufferToDrainEmptyBuffer(t *testing.T) {
	dataChannel := getDataChannel()

	assert.Equal(t, 0, dataChannel.OutgoingMessageBuffer.Len())

	start := time.Now()
	dataChannel.WaitForBufferToDrain(mockLog, 2*time.Second, 10*time.Second)
	elapsed := time.Since(start)

	assert.True(t, elapsed < 200*time.Millisecond, "WaitForBufferToDrain should return immediately for empty buffer")
}

// test WaitForBufferToDrain times out when buffer is not draining
func TestWaitForBufferToDrainTimeout(t *testing.T) {
	dataChannel := getDataChannel()

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[1])
	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[2])
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Len())

	idleTimeout := 500 * time.Millisecond
	start := time.Now()
	dataChannel.WaitForBufferToDrain(mockLog, idleTimeout, 10*time.Second)
	elapsed := time.Since(start)

	assert.True(t, elapsed >= idleTimeout, "WaitForBufferToDrain should wait at least idleTimeout")
	assert.True(t, elapsed < idleTimeout+500*time.Millisecond, "WaitForBufferToDrain should not wait much longer than idleTimeout")
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Len())
}

// test WaitForBufferToDrain returns when buffer drains
func TestWaitForBufferToDrainWithProgress(t *testing.T) {
	dataChannel := getDataChannel()

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[1])
	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[2])
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Len())

	stopCh := make(chan struct{})
	defer close(stopCh)
	go func() {
		select {
		case <-stopCh:
			return
		case <-time.After(100 * time.Millisecond):
		}
		dataChannel.OutgoingMessageBuffer.Mutex.Lock()
		elem := dataChannel.OutgoingMessageBuffer.Messages.Front()
		dataChannel.OutgoingMessageBuffer.Mutex.Unlock()
		if elem != nil {
			dataChannel.RemoveDataFromOutgoingMessageBuffer(elem)
		}
		select {
		case <-stopCh:
			return
		case <-time.After(100 * time.Millisecond):
		}
		dataChannel.OutgoingMessageBuffer.Mutex.Lock()
		elem = dataChannel.OutgoingMessageBuffer.Messages.Front()
		dataChannel.OutgoingMessageBuffer.Mutex.Unlock()
		if elem != nil {
			dataChannel.RemoveDataFromOutgoingMessageBuffer(elem)
		}
	}()

	start := time.Now()
	dataChannel.WaitForBufferToDrain(mockLog, 2*time.Second, 10*time.Second)
	elapsed := time.Since(start)

	assert.True(t, elapsed < 500*time.Millisecond, "WaitForBufferToDrain should return once buffer is empty")
	assert.Equal(t, 0, dataChannel.OutgoingMessageBuffer.Len())
}

// test WaitForBufferToDrain respects maxWaitTime even when progress is being made
func TestWaitForBufferToDrainMaxWaitTime(t *testing.T) {
	dataChannel := getDataChannel()

	// Add enough messages so steady removal shows progress but doesn't fully drain
	for i := 0; i < 6; i++ {
		dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[i])
	}
	assert.Equal(t, 6, dataChannel.OutgoingMessageBuffer.Len())

	// Remove one message every 200ms — enough to reset idle timer (< 500ms)
	// At maxWait (800ms) only ~4 removed from 6, so buffer won't fully drain
	stopCh := make(chan struct{})
	defer close(stopCh)
	go func() {
		for i := 0; i < 20; i++ {
			select {
			case <-stopCh:
				return
			case <-time.After(200 * time.Millisecond):
			}
			dataChannel.OutgoingMessageBuffer.Mutex.Lock()
			elem := dataChannel.OutgoingMessageBuffer.Messages.Front()
			dataChannel.OutgoingMessageBuffer.Mutex.Unlock()
			if elem != nil {
				dataChannel.RemoveDataFromOutgoingMessageBuffer(elem)
			}
		}
	}()

	idleTimeout := 500 * time.Millisecond
	maxWait := 800 * time.Millisecond
	start := time.Now()
	dataChannel.WaitForBufferToDrain(mockLog, idleTimeout, maxWait)
	elapsed := time.Since(start)

	// Without the goroutine, would exit at ~500ms via idleTimeout.
	// With progress every 200ms, idle timer keeps resetting, so it exits at ~800ms via maxWaitTime.
	assert.True(t, elapsed >= maxWait, "WaitForBufferToDrain should wait at least maxWaitTime")
	assert.True(t, elapsed < maxWait+500*time.Millisecond, "WaitForBufferToDrain should not wait much longer than maxWaitTime")
	// Buffer should still have remaining messages
	assert.True(t, dataChannel.OutgoingMessageBuffer.Len() > 0, "Buffer should not be fully drained")
}

func TestSendStreamDataMessage(t *testing.T) {
	dataChannel := getDataChannel()

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	dataChannel.SendStreamDataMessage(mockLog, mgsContracts.Output, payload)

	assert.Equal(t, streamDataSequenceNumber+1, dataChannel.StreamDataSequenceNumber)
	assert.Equal(t, 1, dataChannel.OutgoingMessageBuffer.Messages.Len())
	mockWsChannel.AssertExpectations(t)
}

func TestSendStreamDataMessageWhenPayloadTypeIsStdErr(t *testing.T) {
	dataChannel := getDataChannel()
	mockCipher := &cryptoMocks.IBlockCipher{}
	dataChannel.blockCipher = mockCipher
	dataChannel.encryptionEnabled = true

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	mockCipher.On("EncryptWithAESGCM", payload).Return([]byte("STDERR: error"), nil)

	dataChannel.SendStreamDataMessage(mockLog, mgsContracts.StdErr, payload)

	assert.Equal(t, streamDataSequenceNumber+1, dataChannel.StreamDataSequenceNumber)
	assert.Equal(t, 1, dataChannel.OutgoingMessageBuffer.Messages.Len())
	mockCipher.AssertExpectations(t)
	mockWsChannel.AssertExpectations(t)
}

func TestSendStreamDataMessageWhenPayloadTypeIsExitCode(t *testing.T) {
	dataChannel := getDataChannel()
	mockCipher := &cryptoMocks.IBlockCipher{}
	dataChannel.blockCipher = mockCipher
	dataChannel.encryptionEnabled = true

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	mockCipher.On("EncryptWithAESGCM", payload).Return([]byte("ExitCode=1"), nil)

	dataChannel.SendStreamDataMessage(mockLog, mgsContracts.ExitCode, payload)

	assert.Equal(t, streamDataSequenceNumber+1, dataChannel.StreamDataSequenceNumber)
	assert.Equal(t, 1, dataChannel.OutgoingMessageBuffer.Messages.Len())
	mockCipher.AssertExpectations(t)
	mockWsChannel.AssertExpectations(t)
}

func TestSendStreamDataMessageWithStreamDataSequenceNumberMutexLocked(t *testing.T) {
	dataChannel := getDataChannel()
	mockCipher := &cryptoMocks.IBlockCipher{}
	dataChannel.blockCipher = mockCipher
	dataChannel.encryptionEnabled = true

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	mockCipher.On("EncryptWithAESGCM", payload).Return([]byte("testPayload"), nil)
	isLockedChan := make(chan struct{})
	go func() {
		dataChannel.StreamDataSequenceNumberMutex.Lock()
		isLockedChan <- struct{}{}
		time.Sleep(1000 * time.Millisecond)
		dataChannel.StreamDataSequenceNumberMutex.Unlock()
	}()

	select {
	case <-isLockedChan:
	case <-time.After(1000 * time.Millisecond):
		assert.Fail(t, "test setup timed out")
	}

	go func() {
		dataChannel.SendStreamDataMessage(mockLog, mgsContracts.Output, payload)
	}()
	go func() {
		dataChannel.SendStreamDataMessage(mockLog, mgsContracts.StdErr, payload)
	}()
	time.Sleep(500 * time.Millisecond)
	assert.Equal(t, streamDataSequenceNumber, dataChannel.StreamDataSequenceNumber)
	assert.Equal(t, 0, dataChannel.OutgoingMessageBuffer.Messages.Len())
	time.Sleep(1000 * time.Millisecond)
	assert.Equal(t, streamDataSequenceNumber+2, dataChannel.StreamDataSequenceNumber)
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Messages.Len())
	mockCipher.AssertExpectations(t)
	mockWsChannel.AssertExpectations(t)
}

func TestSendStreamDataMessageWhenPayloadIsEmpty(t *testing.T) {
	dataChannel := getDataChannel()
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel

	dataChannel.SendStreamDataMessage(mockLog, mgsContracts.Output, []byte(""))

	assert.Equal(t, streamDataSequenceNumber, dataChannel.StreamDataSequenceNumber)
	assert.Equal(t, 0, dataChannel.OutgoingMessageBuffer.Messages.Len())
	mockChannel.AssertNotCalled(t, "SendMessage", mock.Anything, mock.Anything, mock.Anything)
}

func TestResendStreamDataMessageScheduler(t *testing.T) {
	dataChannel := getDataChannel()

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[0])

	var wg sync.WaitGroup
	wg.Add(1)
	// Spawning a separate go routine to close websocket connection.
	// This is required as ResendStreamDataMessageScheduler has a for loop which will continuosly resend data until channel is closed.
	go func() {
		time.Sleep(220 * time.Millisecond)
		wg.Done()
	}()

	dataChannel.ResendStreamDataMessageScheduler(mockLog)

	wg.Wait()
	mockWsChannel.AssertExpectations(t)
}

// TestResendSchedulerStopsOnClose verifies the resend scheduler goroutine exits
// after Close() signals it, even when a never-acknowledged message remains in
// the outgoing buffer (regression test for the orphan session-worker leak).
func TestResendSchedulerStopsOnClose(t *testing.T) {
	dataChannel := getDataChannel()

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	mockWsChannel.On("Close", mock.Anything).Return(nil)

	// Leave a message in the buffer that never gets acknowledged.
	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[0])

	stopped := make(chan struct{})
	go func() {
		dataChannel.runResendScheduler(mockLog)
		close(stopped)
	}()

	// Give the loop a moment to start, then close the channel.
	time.Sleep(50 * time.Millisecond)
	err := dataChannel.Close(mockLog)
	assert.Nil(t, err)

	select {
	case <-stopped:
		// Scheduler exited as expected.
	case <-time.After(5 * time.Second):
		t.Fatal("resend scheduler did not exit after Close()")
	}

	// Close() must also clear the outgoing buffer so no stuck message remains.
	assert.Equal(t, 0, dataChannel.OutgoingMessageBuffer.Messages.Len())
}

// TestResendSchedulerSurvivesClosedSocket verifies a closed-socket send error
// (as seen during Reconnect) does not stop the resend loop; only Close() does.
func TestResendSchedulerSurvivesClosedSocket(t *testing.T) {
	dataChannel := getDataChannel()
	closedWsChannel := &communicatorMocks.IWebSocketChannel{}
	closedWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).
		Return(errors.New("websocket: close sent"))
	closedWsChannel.On("Close", mock.Anything).Return(nil)
	dataChannel.wsChannel = closedWsChannel

	// Stale LastSentTime so the message is eligible for resend every tick.
	staleMessage := StreamingMessage{streamingMessages[0].Content, 0, time.Now().Add(-time.Hour)}
	dataChannel.AddDataToOutgoingMessageBuffer(staleMessage)

	stopped := make(chan struct{})
	go func() {
		dataChannel.runResendScheduler(mockLog)
		close(stopped)
	}()

	// Long enough for several resend attempts to fail.
	time.Sleep(500 * time.Millisecond)
	select {
	case <-stopped:
		t.Fatal("resend scheduler exited on a closed-socket send error")
	default:
	}

	assert.Nil(t, dataChannel.Close(mockLog))
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("resend scheduler did not exit after Close()")
	}
}

// TestResendSchedulerReleasesMutexOnUnexpectedElement verifies a non-StreamingMessage
// element in the buffer does not leave the buffer mutex locked.
func TestResendSchedulerReleasesMutexOnUnexpectedElement(t *testing.T) {
	dataChannel := getDataChannel()
	mockWsChannel.On("Close", mock.Anything).Return(nil)

	dataChannel.OutgoingMessageBuffer.Mutex.Lock()
	dataChannel.OutgoingMessageBuffer.Messages.PushBack("not a StreamingMessage")
	dataChannel.OutgoingMessageBuffer.Mutex.Unlock()

	stopped := make(chan struct{})
	go func() {
		dataChannel.runResendScheduler(mockLog)
		close(stopped)
	}()

	// Let the loop hit the bad element a few times.
	time.Sleep(3 * mgsConfig.ResendSleepInterval)

	// Close() takes the buffer mutex; it would block if the loop leaked it.
	closed := make(chan struct{})
	go func() {
		dataChannel.Close(mockLog)
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close() blocked: buffer mutex left locked")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("resend scheduler did not exit after Close()")
	}
}

// TestPrepareToCloseChannelPollerExitsAfterTimeout verifies the buffer poller
// started by PrepareToCloseChannel exits once the buffer empties, even after
// PrepareToCloseChannel has already returned on its timeout.
func TestPrepareToCloseChannelPollerExitsAfterTimeout(t *testing.T) {
	dataChannel := getDataChannel()
	mockWsChannel.On("Close", mock.Anything).Return(nil)

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[0])
	dataChannel.PrepareToCloseChannel(mockLog) // returns on the 2s timeout

	// Clearing the buffer lets the poller reach its send on done.
	dataChannel.Close(mockLog)

	deadline := time.Now().Add(2 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		if !strings.Contains(string(buf[:n]), "PrepareToCloseChannel.func") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("PrepareToCloseChannel poller goroutine did not exit")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestProcessAcknowledgedMessage(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[0])
	dataStreamAcknowledgeContent := mgsContracts.AcknowledgeContent{
		MessageType:         mgsContracts.InputStreamDataMessage,
		MessageId:           messageId,
		SequenceNumber:      0,
		IsSequentialMessage: true,
	}

	dataChannel.ProcessAcknowledgedMessage(mockLog, dataStreamAcknowledgeContent)

	assert.Equal(t, 0, dataChannel.OutgoingMessageBuffer.Messages.Len())
}

func TestSendAcknowledgeMessage(t *testing.T) {
	dataChannel := getDataChannel()

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	agentMessage := getAgentMessage(int64(1), mgsContracts.InputStreamDataMessage, uint32(mgsContracts.Output), []byte(""))

	dataChannel.SendAcknowledgeMessage(mockLog, *agentMessage)

	mockWsChannel.AssertExpectations(t)
}

func TestSendAgentSessionStateMessage(t *testing.T) {
	dataChannel := getDataChannel()

	mockWsChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	dataChannel.SendAgentSessionStateMessage(mockLog, mgsContracts.Connected)

	mockWsChannel.AssertExpectations(t)
}

func TestAddDataToOutgoingMessageBuffer(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.OutgoingMessageBuffer.Capacity = 2

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[0])
	assert.Equal(t, 1, dataChannel.OutgoingMessageBuffer.Messages.Len())
	bufferedStreamMessage := dataChannel.OutgoingMessageBuffer.Messages.Front().Value.(StreamingMessage)
	assert.Equal(t, int64(0), bufferedStreamMessage.SequenceNumber)

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[1])
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Messages.Len())
	bufferedStreamMessage = dataChannel.OutgoingMessageBuffer.Messages.Front().Value.(StreamingMessage)
	assert.Equal(t, int64(0), bufferedStreamMessage.SequenceNumber)
	bufferedStreamMessage = dataChannel.OutgoingMessageBuffer.Messages.Back().Value.(StreamingMessage)
	assert.Equal(t, int64(1), bufferedStreamMessage.SequenceNumber)

	dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[2])
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Messages.Len())
	bufferedStreamMessage = dataChannel.OutgoingMessageBuffer.Messages.Front().Value.(StreamingMessage)
	assert.Equal(t, int64(0), bufferedStreamMessage.SequenceNumber)
	bufferedStreamMessage = dataChannel.OutgoingMessageBuffer.Messages.Back().Value.(StreamingMessage)
	assert.Equal(t, int64(1), bufferedStreamMessage.SequenceNumber)
}

func TestRemoveDataFromOutgoingMessageBuffer(t *testing.T) {
	dataChannel := getDataChannel()
	for i := 0; i < 3; i++ {
		dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[i])
	}

	dataChannel.RemoveDataFromOutgoingMessageBuffer(dataChannel.OutgoingMessageBuffer.Messages.Front())
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Messages.Len())
}

func TestAddDataToIncomingMessageBuffer(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.IncomingMessageBuffer.Capacity = 2

	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[0])
	assert.Equal(t, 1, len(dataChannel.IncomingMessageBuffer.Messages))
	bufferedStreamMessage := dataChannel.IncomingMessageBuffer.Messages[0]
	assert.Equal(t, int64(0), bufferedStreamMessage.SequenceNumber)

	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[1])
	assert.Equal(t, 2, len(dataChannel.IncomingMessageBuffer.Messages))
	bufferedStreamMessage = dataChannel.IncomingMessageBuffer.Messages[0]
	assert.Equal(t, int64(0), bufferedStreamMessage.SequenceNumber)
	bufferedStreamMessage = dataChannel.IncomingMessageBuffer.Messages[1]
	assert.Equal(t, int64(1), bufferedStreamMessage.SequenceNumber)

	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[2])
	assert.Equal(t, 2, len(dataChannel.IncomingMessageBuffer.Messages))
	bufferedStreamMessage = dataChannel.IncomingMessageBuffer.Messages[0]
	assert.Equal(t, int64(0), bufferedStreamMessage.SequenceNumber)
	bufferedStreamMessage = dataChannel.IncomingMessageBuffer.Messages[1]
	assert.Equal(t, int64(1), bufferedStreamMessage.SequenceNumber)
	bufferedStreamMessage = dataChannel.IncomingMessageBuffer.Messages[2]
	assert.Nil(t, bufferedStreamMessage.Content)
}

func TestRemoveDataFromIncomingMessageBuffer(t *testing.T) {
	dataChannel := getDataChannel()
	for i := 0; i < 3; i++ {
		dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[i])
	}

	dataChannel.RemoveDataFromIncomingMessageBuffer(0)
	assert.Equal(t, 2, len(dataChannel.IncomingMessageBuffer.Messages))
}

func TestDataChannelIncomingMessageHandlerForExpectedInputStreamDataMessage(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.Pause = true
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel

	mockChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	// First scenario is to test when incoming message sequence number matches with expected sequence number
	// and no message found in IncomingMessageBuffer
	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[0])
	assert.Nil(t, err)
	assert.Equal(t, int64(1), dataChannel.ExpectedSequenceNumber)
	assert.Equal(t, 0, len(dataChannel.IncomingMessageBuffer.Messages))
	mockChannel.AssertNumberOfCalls(t, "SendMessage", 1)
	assert.Equal(t, false, dataChannel.Pause)

	// Second scenario is to test when incoming message sequence number matches with expected sequence number
	// and there are more messages found in IncomingMessageBuffer to be processed
	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[2])
	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[6])
	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[4])
	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[3])

	err = dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[1])
	assert.Nil(t, err)
	assert.Equal(t, int64(5), dataChannel.ExpectedSequenceNumber)
	assert.Equal(t, 1, len(dataChannel.IncomingMessageBuffer.Messages))
	mockChannel.AssertNumberOfCalls(t, "SendMessage", 2)

	// All messages from buffer should get processed except sequence number 6 as expected number to be processed at this time is 5
	bufferedStreamMessage := dataChannel.IncomingMessageBuffer.Messages[6]
	assert.Equal(t, int64(6), bufferedStreamMessage.SequenceNumber)
}

func TestDataChannelIncomingMessageHandlerForUnexpectedInputStreamDataMessage(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.Pause = true
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel
	dataChannel.IncomingMessageBuffer.Capacity = 2

	mockChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[1])
	assert.Nil(t, err)

	err = dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[2])
	assert.Nil(t, err)

	err = dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[3])
	assert.Nil(t, err)

	assert.Equal(t, expectedSequenceNumber, dataChannel.ExpectedSequenceNumber)
	assert.Equal(t, 2, len(dataChannel.IncomingMessageBuffer.Messages))
	mockChannel.AssertNumberOfCalls(t, "SendMessage", 2)
	assert.Equal(t, false, dataChannel.Pause)

	bufferedStreamMessage := dataChannel.IncomingMessageBuffer.Messages[1]
	assert.Equal(t, int64(1), bufferedStreamMessage.SequenceNumber)
	bufferedStreamMessage = dataChannel.IncomingMessageBuffer.Messages[2]
	assert.Equal(t, int64(2), bufferedStreamMessage.SequenceNumber)
	bufferedStreamMessage = dataChannel.IncomingMessageBuffer.Messages[3]
	assert.Nil(t, bufferedStreamMessage.Content)
}

func TestDataChannelIncomingMessageHandlerForAlreadyProcessedInputStreamDataMessage(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.Pause = true
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel

	mockChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	// First scenario is to test when incoming message sequence number matches with expected sequence number
	// and no message found in IncomingMessageBuffer
	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[0])
	assert.Nil(t, err)
	assert.Equal(t, int64(1), dataChannel.ExpectedSequenceNumber)
	assert.Equal(t, 0, len(dataChannel.IncomingMessageBuffer.Messages))
	mockChannel.AssertNumberOfCalls(t, "SendMessage", 1)
	assert.Equal(t, false, dataChannel.Pause)

	// Second scenario is to test when incoming message sequence number is less with expected sequence number
	err = dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[0])
	assert.Nil(t, err)
	// verify it should resend the ack message
	mockChannel.AssertNumberOfCalls(t, "SendMessage", 2)
}

func TestDataChannelIncomingMessageHandlerForExpectedInputStreamDataMessageWhenHandlerNotReady(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.inputStreamMessageHandler = inputStreamMessageHandlerNotReady
	dataChannel.Pause = true
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel

	mockChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[0])
	assert.Nil(t, err)
	assert.Equal(t, int64(1), dataChannel.ExpectedSequenceNumber)
	assert.Equal(t, 0, len(dataChannel.IncomingMessageBuffer.Messages))
	mockChannel.AssertNumberOfCalls(t, "SendMessage", 1)
	assert.Equal(t, false, dataChannel.Pause)

	dataChannel.handshake.complete = true

	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[2])
	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[6])
	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[4])
	dataChannel.AddDataToIncomingMessageBuffer(streamingMessages[3])

	err = dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[1])
	assert.Nil(t, err)
	assert.Equal(t, int64(1), dataChannel.ExpectedSequenceNumber)
	// All messages except 1 should be in the buffer as handler is not ready to process
	assert.Equal(t, 4, len(dataChannel.IncomingMessageBuffer.Messages))

	// InputStreamMessageHandler is ready; resend the packet 1
	dataChannel.inputStreamMessageHandler = inputStreamMessageHandler
	err = dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessages[1])
	assert.Nil(t, err)
	assert.Equal(t, int64(5), dataChannel.ExpectedSequenceNumber)
	// All messages should be processed except 6 in the buffer as packet 5 had not yet arrived
	assert.Equal(t, 1, len(dataChannel.IncomingMessageBuffer.Messages))
	mockChannel.AssertNumberOfCalls(t, "SendMessage", 2)
}

func TestDataChannelIncomingMessageHandlerForAcknowledgeMessage(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.Pause = true
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel
	for i := 0; i < 3; i++ {
		dataChannel.AddDataToOutgoingMessageBuffer(streamingMessages[i])
	}

	acknowledgeContent := &mgsContracts.AcknowledgeContent{
		MessageType:         mgsContracts.AcknowledgeMessage,
		MessageId:           messageId,
		SequenceNumber:      1,
		IsSequentialMessage: true,
	}
	payload, _ = acknowledgeContent.Serialize(mockLog)
	agentMessage := getAgentMessage(0, mgsContracts.AcknowledgeMessage, uint32(0), payload)
	serializedAgentMessage, _ := agentMessage.Serialize(mockLog)

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessage)

	assert.Nil(t, err)
	assert.Equal(t, 2, dataChannel.OutgoingMessageBuffer.Messages.Len())
	assert.Equal(t, false, dataChannel.Pause)
}

func TestDataChannelIncomingMessageHandlerForChannelClosedMessage(t *testing.T) {
	dataChannel := getDataChannel()
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel

	mockCancelFlag.On("Set", mock.Anything)

	channelClosedMessage := &mgsContracts.ChannelClosed{
		MessageType:   mgsContracts.ChannelClosedMessage,
		MessageId:     messageId,
		DestinationId: messageId,
		SessionId:     messageId,
		SchemaVersion: 1,
		CreatedDate:   "2018-06-30",
	}
	payload, _ = channelClosedMessage.Serialize(mockLog)
	agentMessage := getAgentMessage(0, mgsContracts.ChannelClosedMessage, uint32(0), payload)
	serializedAgentMessage, _ := agentMessage.Serialize(mockLog)

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessage)

	assert.Nil(t, err)
	assert.Equal(t, 0, dataChannel.OutgoingMessageBuffer.Messages.Len())
	mockCancelFlag.AssertExpectations(t)
}

func TestDataChannelIncomingMessageHandlerForPausePublicationMessage(t *testing.T) {
	dataChannel := getDataChannel()

	agentMessage := getAgentMessage(0, mgsContracts.PausePublicationMessage, uint32(0), payload)
	serializedAgentMessage, _ := agentMessage.Serialize(mockLog)

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessage)

	assert.Nil(t, err)
	assert.Equal(t, true, dataChannel.Pause)
}

func TestDataChannelIncomingMessageHandlerForStartPublicationMessage(t *testing.T) {
	dataChannel := getDataChannel()

	agentMessage := getAgentMessage(0, mgsContracts.StartPublicationMessage, uint32(0), payload)
	serializedAgentMessage, _ := agentMessage.Serialize(mockLog)

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, serializedAgentMessage)

	assert.Nil(t, err)
	assert.Equal(t, false, dataChannel.Pause)
}

func TestDataChannelHandshakeResponse(t *testing.T) {
	dataChannel := getDataChannel()

	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel
	mockCipher := &cryptoMocks.IBlockCipher{}
	dataChannel.blockCipher = mockCipher
	// Default channel is not buffered, this causes a deadlock. Make the channel buffered.
	dataChannel.handshake.responseChan = make(chan bool, 1)
	dataChannel.encryptionEnabled = false

	handshakeResponsePayload, _ := json.Marshal(buildHandshakeResponse())
	agentMessageBytes, _ := getAgentMessage(int64(0), mgsContracts.InputStreamDataMessage,
		uint32(mgsContracts.HandshakeResponse), handshakeResponsePayload).Serialize(mockLog)

	mockChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	mockCipher.On("UpdateEncryptionKey", mockLog, datakey, sessionId, instanceId, mock.Anything).Return(nil)

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, agentMessageBytes)
	assert.Nil(t, err)
	assert.True(t, dataChannel.encryptionEnabled)
	assert.True(t, <-dataChannel.handshake.responseChan)
	assert.Equal(t, versionString, dataChannel.handshake.clientVersion)

	mockChannel.AssertExpectations(t)
	mockCipher.AssertExpectations(t)
	mockCancelFlag.AssertExpectations(t)
}

func TestDataChannelHandshakeResponseEncryptionClientFailure(t *testing.T) {
	dataChannel := getDataChannel()

	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel
	mockCipher := &cryptoMocks.IBlockCipher{}
	dataChannel.blockCipher = mockCipher
	// Default channel is not buffered, this causes a deadlock. Make the channel buffered for test.
	dataChannel.handshake.responseChan = make(chan bool, 1)
	dataChannel.encryptionEnabled = false

	handshakeResponsePayload, _ := json.Marshal(buildHandshakeResponseEncryptionFailed())
	agentMessageBytes, _ := getAgentMessage(int64(0), mgsContracts.InputStreamDataMessage,
		uint32(mgsContracts.HandshakeResponse), handshakeResponsePayload).Serialize(mockLog)
	mockChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	mockCancelFlag.On("Set", task.Canceled).Return()

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, agentMessageBytes)

	assert.Nil(t, err)
	assert.False(t, dataChannel.encryptionEnabled)
	assert.NotNil(t, dataChannel.handshake.error)
	assert.True(t, <-dataChannel.handshake.responseChan)
	mockChannel.AssertExpectations(t)
	mockCancelFlag.AssertExpectations(t)
}

func TestDataChannelHandshakeResponseEncryptionAgentFailure(t *testing.T) {
	dataChannel := getDataChannel()

	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel
	mockCipher := &cryptoMocks.IBlockCipher{}
	dataChannel.blockCipher = mockCipher
	// Default channel is not buffered, this causes a deadlock. Make the channel buffered for test.
	dataChannel.handshake.responseChan = make(chan bool, 1)
	dataChannel.encryptionEnabled = false

	handshakeResponsePayload, _ := json.Marshal(buildHandshakeResponse())
	agentMessageBytes, _ := getAgentMessage(int64(0), mgsContracts.InputStreamDataMessage,
		uint32(mgsContracts.HandshakeResponse), handshakeResponsePayload).Serialize(mockLog)

	// Account for acknowledgements being sent
	mockChannel.On("SendMessage", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	// Throw error when processing handshake response
	errorString := "Failed to update encryption key. Something bad happened."
	mockCipher.On("UpdateEncryptionKey", mockLog, datakey, sessionId, instanceId, mock.Anything).Return(errors.New(errorString))

	mockCancelFlag.On("Set", task.Canceled).Return()

	err := dataChannel.dataChannelIncomingMessageHandler(mockLog, agentMessageBytes)

	assert.Nil(t, err)
	assert.False(t, dataChannel.encryptionEnabled)
	assert.Contains(t, dataChannel.handshake.error.Error(), errorString)
	assert.True(t, <-dataChannel.handshake.responseChan)
	mockChannel.AssertExpectations(t)
	mockCancelFlag.AssertExpectations(t)
}

func TestDataChannelHandshakeInitiate(t *testing.T) {
	dataChannel := getDataChannel()
	mockChannel := &communicatorMocks.IWebSocketChannel{}
	dataChannel.wsChannel = mockChannel

	// Set up block cipher
	mockCipher.On("GetKMSKeyId").Return(kmskey)
	mockCipher.On("GetRandomChallenge").Return("aaaabbbbccccdddd")
	dataChannel.blockCipher = mockCipher
	dataChannel.encryptionEnabled = true

	// Mocking sending of handshake request
	handshakeRequestPayload, _ := json.Marshal(dataChannel.buildHandshakeRequestPayload(mockLog, true, sessionTypeRequest))
	handshakeRequestMatcher := func(sentData []byte) bool {
		agentMessage := mgsContracts.AgentMessage{}
		agentMessage.Deserialize(mockLog, sentData)
		return bytes.Equal(agentMessage.Payload, handshakeRequestPayload)
	}
	mockChannel.On("SendMessage", mockLog, mock.MatchedBy(handshakeRequestMatcher), mock.Anything).Return(nil)

	// Mock sending of encryption challenge
	encChallengeRequestMatcher := func(sentData []byte) bool {
		agentMessage := mgsContracts.AgentMessage{}
		agentMessage.Deserialize(mockLog, sentData)
		var encChallengeReq = mgsContracts.EncryptionChallengeRequest{}
		json.Unmarshal(agentMessage.Payload, &encChallengeReq)
		return len(encChallengeReq.Challenge) == 64 && agentMessage.PayloadType == uint32(mgsContracts.EncChallengeRequest)
	}
	mockCipher.On("EncryptWithAESGCM", mock.AnythingOfType("[]uint8")).Return(func(s []byte) []byte { return s }, nil)
	mockChannel.On("SendMessage", mockLog, mock.MatchedBy(encChallengeRequestMatcher), mock.Anything).Return(nil)

	// Mock sending of handshake complete
	handshakeCompleteMatcher := func(sentData []uint8) bool {
		agentMessage := mgsContracts.AgentMessage{}
		agentMessage.Deserialize(mockLog, sentData)
		var sentHandshakeComplete = mgsContracts.HandshakeCompletePayload{}
		json.Unmarshal(agentMessage.Payload, &sentHandshakeComplete)
		handshakeComplete := dataChannel.buildHandshakeCompletePayload(mockLog)
		return sentHandshakeComplete.CustomerMessage == handshakeComplete.CustomerMessage &&
			agentMessage.PayloadType == uint32(mgsContracts.HandshakeComplete)
	}
	mockChannel.On("SendMessage", mockLog, mock.MatchedBy(handshakeCompleteMatcher), mock.Anything).Return(nil)

	// Default channel is not buffered, this causes a deadlock. Make the channel buffered for test.
	dataChannel.handshake.responseChan = make(chan bool, 1)
	dataChannel.handshake.responseChan <- true
	dataChannel.handshake.encryptionConfirmedChan = make(chan bool, 1)
	dataChannel.handshake.encryptionConfirmedChan <- true

	// This is necessary because PerformHandshake initializes the cipher
	newBlockCipher = func(context context.T, kmsKeyId string) (blockCipher crypto.IBlockCipher, err error) {
		return mockCipher, nil
	}

	err := dataChannel.PerformHandshake(mockLog, kmskey, true, sessionTypeRequest)

	assert.Nil(t, err)
	assert.True(t, dataChannel.handshake.complete)
	assert.Nil(t, dataChannel.handshake.error)
	mockCipher.AssertExpectations(t)
	mockChannel.AssertExpectations(t)
}

func TestBuildHandshakeCompletePayload(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.SetSeparateOutputPayload(true)
	handshake := Handshake{}
	handshake.clientVersion = "1.2.219"
	handshake.handshakeEndTime = time.Now()
	handshake.handshakeStartTime = time.Now().Add(-1 * time.Second)

	dataChannel.handshake = handshake
	dataChannel.encryptionEnabled = true

	handshakeComplete := dataChannel.buildHandshakeCompletePayload(mockLog)
	assert.True(t, strings.Contains(handshakeComplete.CustomerMessage, "Please update session manager plugin version"+
		" (minimum required version 1.2.312.0) for fully support of separate StdOut/StdErr output."))
	assert.True(t, strings.Contains(handshakeComplete.CustomerMessage, "This session is encrypted using AWS KMS."))
}

func TestBuildHandshakeCompletePayloadWithoutVersionUpdateNotification(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.SetSeparateOutputPayload(true)
	handshake := Handshake{}
	handshake.clientVersion = "1.2.400"
	handshake.handshakeEndTime = time.Now()
	handshake.handshakeStartTime = time.Now().Add(-1 * time.Second)

	dataChannel.handshake = handshake
	dataChannel.encryptionEnabled = true

	handshakeComplete := dataChannel.buildHandshakeCompletePayload(mockLog)
	assert.False(t, strings.Contains(handshakeComplete.CustomerMessage, "Please update session manager plugin version"))
	assert.True(t, strings.Contains(handshakeComplete.CustomerMessage, "This session is encrypted using AWS KMS."))
}

func TestGetSeparateOutputPayload(t *testing.T) {
	dataChannel := getDataChannel()
	dataChannel.SetSeparateOutputPayload(true)
	assert.True(t, dataChannel.GetSeparateOutputPayload())
}

func getDataChannel() *DataChannel {
	dataChannel := &DataChannel{}
	dataChannel.Initialize(mockContext,
		mockService,
		sessionId,
		clientId,
		instanceId,
		mgsConfig.RolePublishSubscribe,
		mockCancelFlag,
		inputStreamMessageHandler)
	dataChannel.wsChannel = mockWsChannel
	return dataChannel
}

// getAgentAndStreamingMessageList returns a list of serialized agent messages and corresponding streaming messages
func getAgentAndStreamingMessageList(size int) (serializedAgentMessage [][]byte, streamingMessages []StreamingMessage) {
	var payload string
	streamingMessages = make([]StreamingMessage, size)
	serializedAgentMessage = make([][]byte, size)
	for i := 0; i < size; i++ {
		payload = "testPayload" + strconv.Itoa(i)
		agentMessage := getAgentMessage(int64(i), mgsContracts.InputStreamDataMessage, uint32(mgsContracts.Output), []byte(payload))
		serializedAgentMessage[i], _ = agentMessage.Serialize(mockLog)
		streamingMessages[i] = StreamingMessage{
			serializedAgentMessage[i],
			int64(i),
			time.Now(),
		}
	}
	return
}

// getAgentMessage constructs and returns AgentMessage with given sequenceNumber, messageType & payload
func getAgentMessage(sequenceNumber int64, messageType string, payloadType uint32, payload []byte) *mgsContracts.AgentMessage {
	messageUUID, _ := uuid.Parse(messageId)

	var flag uint64 = 2 // Default: Bit 1 is set when this message is the final message in the sequence.

	if sequenceNumber == 0 {
		flag = 1
	}
	agentMessage := mgsContracts.AgentMessage{
		MessageType:    messageType,
		SchemaVersion:  schemaVersion,
		CreatedDate:    createdDate,
		SequenceNumber: sequenceNumber,
		Flags:          flag,
		MessageId:      messageUUID,
		PayloadType:    payloadType,
		Payload:        payload,
	}
	return &agentMessage
}

func buildHandshakeResponse() mgsContracts.HandshakeResponsePayload {
	handshakeResponse := mgsContracts.HandshakeResponsePayload{}
	handshakeResponse.ClientVersion = versionString
	handshakeResponse.ProcessedClientActions = []mgsContracts.ProcessedClientAction{}

	processedAction := mgsContracts.ProcessedClientAction{}
	processedAction.ActionType = mgsContracts.KMSEncryption
	processedAction.ActionStatus = mgsContracts.Success
	processedAction.ActionResult, _ = json.Marshal(mgsContracts.KMSEncryptionResponse{KMSCipherTextKey: datakey})
	handshakeResponse.ProcessedClientActions = append(handshakeResponse.ProcessedClientActions, processedAction)

	processedAction = mgsContracts.ProcessedClientAction{}
	processedAction.ActionType = mgsContracts.SessionType
	processedAction.ActionStatus = mgsContracts.Success
	handshakeResponse.ProcessedClientActions = append(handshakeResponse.ProcessedClientActions, processedAction)
	return handshakeResponse
}

func buildHandshakeResponseEncryptionFailed() mgsContracts.HandshakeResponsePayload {
	handshakeResponse := mgsContracts.HandshakeResponsePayload{}
	handshakeResponse.ClientVersion = versionString
	handshakeResponse.ProcessedClientActions = []mgsContracts.ProcessedClientAction{}

	processedAction := mgsContracts.ProcessedClientAction{}
	processedAction.ActionType = mgsContracts.KMSEncryption
	processedAction.ActionStatus = mgsContracts.Failed
	processedAction.Error = "KMSError"
	handshakeResponse.ProcessedClientActions = append(handshakeResponse.ProcessedClientActions, processedAction)
	return handshakeResponse
}

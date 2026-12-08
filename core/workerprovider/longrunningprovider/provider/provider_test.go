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

// Package provider implements logic for allowing interaction with worker processes
package provider

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/log"
	logmocks "github.com/aws/amazon-ssm-agent/agent/mocks/log"
	identityMocks "github.com/aws/amazon-ssm-agent/common/identity/mocks"
	"github.com/aws/amazon-ssm-agent/common/message"
	contextmocks "github.com/aws/amazon-ssm-agent/core/app/context/mocks"
	"github.com/aws/amazon-ssm-agent/core/executor"
	executormocks "github.com/aws/amazon-ssm-agent/core/executor/mocks"
	"github.com/aws/amazon-ssm-agent/core/workerprovider/longrunningprovider/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
)

type WorkerProviderTestSuite struct {
	suite.Suite
	mockLog  log.T
	process  *model.Process
	provider *WorkerProvider
	exec     *executormocks.IExecutor
	config   *model.WorkerConfig
	context  *contextmocks.ICoreAgentContext
}

func (suite *WorkerProviderTestSuite) SetupTest() {
	coreContext := &contextmocks.ICoreAgentContext{}

	agentIdentity := &identityMocks.IAgentIdentity{}
	agentIdentity.On("InstanceID").Return("i-1203030", nil)

	mockLog := logmocks.NewMockLog()
	suite.mockLog = mockLog
	suite.exec = &executormocks.IExecutor{}
	suite.config = &model.WorkerConfig{
		Name: model.SSMAgentWorkerName,
	}

	coreContext.On("Identity").Return(agentIdentity)
	coreContext.On("With", mock.Anything).Return(coreContext)
	coreContext.On("Log").Return(mockLog)

	suite.provider = NewWorkerProvider(coreContext, suite.exec)
	suite.provider.exec = suite.exec
	suite.process = &model.Process{
		Pid:    1000,
		Status: model.Active,
	}
}

// Execute the test suite
func TestWorkerProviderTestSuite(t *testing.T) {
	suite.Run(t, new(WorkerProviderTestSuite))
}

func (suite *WorkerProviderTestSuite) TestStart_NewWorker() {
	var pingResults []*message.Message
	var processes []executor.OsProcess
	configs := make(map[string]*model.WorkerConfig)
	configs[suite.config.Name] = suite.config

	suite.exec.On("Start", suite.config).Return(suite.process, nil)
	suite.exec.On("Processes").Return(processes, nil)

	suite.provider.Start(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())

	assert.Equal(suite.T(), len(suite.provider.workerPool), 1)
	worker := suite.provider.workerPool[model.SSMAgentWorkerName]
	assert.Equal(suite.T(), len(worker.Processes), 1)
	assert.Equal(suite.T(), worker.Processes[1000].Pid, 1000)
	assert.Equal(suite.T(), worker.Processes[1000].Status, model.Active)
}

func (suite *WorkerProviderTestSuite) TestStartProcess_NoWorkerConfig() {
	var emptyPingResults []*message.Message
	var emptyProcesses []executor.OsProcess
	emptyConfig := make(map[string]*model.WorkerConfig)

	suite.exec.On("Processes").Return(emptyProcesses, nil)

	suite.provider.Start(emptyConfig, emptyPingResults)
	suite.exec.AssertExpectations(suite.T())

	assert.Equal(suite.T(), len(suite.provider.workerPool), 0)
}

func (suite *WorkerProviderTestSuite) TestStartProcess_WorkingIsRunning_HealthPing() {
	var pingResults []*message.Message
	var emptyProcesses []executor.OsProcess

	configs := make(map[string]*model.WorkerConfig)
	configs[suite.config.Name] = suite.config

	msg, _ := message.CreateTerminateWorkerResult(model.SSMAgentWorkerName, message.LongRunning, 1, true)
	pingResults = append(pingResults, msg)

	suite.exec.On("Processes").Return(emptyProcesses, nil)
	suite.exec.On("Kill", mock.Anything).Return(nil)
	suite.exec.On("Start", suite.config).Return(suite.process, nil)

	suite.provider.Start(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())

	assert.Equal(suite.T(), len(suite.provider.workerPool), 1)
	worker := suite.provider.workerPool[model.SSMAgentWorkerName]
	assert.Equal(suite.T(), len(worker.Processes), 1)
	assert.Equal(suite.T(), worker.Processes[1000].Pid, 1000)
	assert.Equal(suite.T(), worker.Processes[1000].Status, model.Active)
}

func (suite *WorkerProviderTestSuite) TestKillAllWorkerProcesses_Success() {

	successPid := 10
	failurePid := 11
	suite.provider.workerPool[model.SSMAgentWorkerName] = &model.Worker{
		Name:      model.SSMAgentWorkerName,
		Config:    &model.WorkerConfig{},
		Processes: make(map[int]*model.Process),
	}

	suite.provider.workerPool[model.SSMAgentWorkerName].Processes[10] = &model.Process{
		Pid:    successPid,
		Status: model.Unknown,
	}

	suite.provider.workerPool[model.SSMAgentWorkerName].Processes[11] = &model.Process{
		Pid:    failurePid,
		Status: model.Active,
	}

	suite.exec.On("Kill", mock.Anything).Return(nil)

	suite.provider.KillAllWorkerProcesses()
	suite.exec.AssertExpectations(suite.T())

	assert.Equal(suite.T(), len(suite.provider.workerPool), 1)
	worker := suite.provider.workerPool[model.SSMAgentWorkerName]
	assert.Equal(suite.T(), len(worker.Processes), 0)
}

// A child that has exited is already reaped, so its pid may have been reused: it must not be signalled.
func (suite *WorkerProviderTestSuite) TestKillAllWorkerProcesses_SkipsExitedChild() {
	exited := make(chan struct{})
	close(exited)
	suite.provider.workerPool[model.SSMAgentWorkerName] = &model.Worker{
		Name:      model.SSMAgentWorkerName,
		Config:    &model.WorkerConfig{},
		Processes: map[int]*model.Process{12: {Pid: 12, Status: model.Active, Exited: exited}},
	}

	suite.provider.KillAllWorkerProcesses()

	suite.exec.AssertNotCalled(suite.T(), "Kill", mock.Anything)
	assert.Empty(suite.T(), suite.provider.workerPool[model.SSMAgentWorkerName].Processes)
}

func (suite *WorkerProviderTestSuite) TestKillAllWorkerProcesses_Failure() {

	successPid := 10
	failurePid := 11
	suite.provider.workerPool[model.SSMAgentWorkerName] = &model.Worker{
		Name:      model.SSMAgentWorkerName,
		Config:    &model.WorkerConfig{},
		Processes: make(map[int]*model.Process),
	}

	suite.provider.workerPool[model.SSMAgentWorkerName].Processes[10] = &model.Process{
		Pid:    successPid,
		Status: model.Unknown,
	}

	suite.provider.workerPool[model.SSMAgentWorkerName].Processes[11] = &model.Process{
		Pid:    failurePid,
		Status: model.Active,
	}

	suite.exec.On("Kill", successPid).Return(nil)
	suite.exec.On("Kill", failurePid).Return(fmt.Errorf("SomeError"))

	suite.provider.KillAllWorkerProcesses()
	suite.exec.AssertExpectations(suite.T())

	assert.Equal(suite.T(), len(suite.provider.workerPool), 1)
	worker := suite.provider.workerPool[model.SSMAgentWorkerName]
	assert.Equal(suite.T(), len(worker.Processes), 1)
	assert.Equal(suite.T(), worker.Processes[failurePid].Pid, failurePid)
	assert.Equal(suite.T(), worker.Processes[failurePid].Status, model.Active)
}

func (suite *WorkerProviderTestSuite) TestDiscoverWorker_Fail() {
	var pingResults []*message.Message
	var processes []executor.OsProcess
	newProcess := &executor.OsProcess{
		Executable: "foo",
	}
	processes = append(processes, *newProcess)
	configs := make(map[string]*model.WorkerConfig)
	configs[suite.config.Name] = suite.config

	suite.exec.On("Start", suite.config).Return(suite.process, nil)
	suite.exec.On("Processes").Return(processes, errors.New("mocked process errors"))

	suite.provider.Start(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())
	assert.Equal(suite.T(), len(suite.provider.workerPool), 1)

	configs = make(map[string]*model.WorkerConfig)
	appendMessageUnmatched := &message.Message{
		Topic: "foo",
	}
	appendMessageMatched := &message.Message{
		Topic:   message.GetWorkerHealthResult,
		Payload: []byte("SomePayload"),
	}
	appendMessageError := &message.Message{}
	pingResults = append(pingResults, appendMessageUnmatched, appendMessageMatched, appendMessageError)
	suite.provider.Start(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())
	assert.Equal(suite.T(), len(suite.provider.workerPool), 0)

	configs[suite.config.Name] = &model.WorkerConfig{
		Name:       model.SSMAgentWorkerName,
		BinaryName: "foo",
	}

	suite.exec.On("Processes").Return(processes, nil)
	suite.provider.discoverWorkers(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())

	suite.provider.workerPool[model.SSMAgentWorkerName].Processes[1] = &model.Process{
		Pid:    1,
		Status: model.Unknown,
	}
	suite.exec.On("Kill", mock.Anything).Return(errors.New("mocked Kill error"))
	suite.provider.discoverWorkers(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())

	suite.provider.workerPool[model.SSMAgentWorkerName].Processes[2] = &model.Process{
		Pid:    2,
		Status: model.Unknown,
	}
	suite.provider.discoverWorkers(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())
}

func (suite *WorkerProviderTestSuite) TestStartWorkersIfNotRunning_Fail() {
	var pingResults []*message.Message
	var processes []executor.OsProcess
	configs := make(map[string]*model.WorkerConfig)
	configs[suite.config.Name] = suite.config

	suite.exec.On("Start", suite.config).Return(suite.process, errors.New("mocked Start error"))
	suite.exec.On("Processes").Return(processes, errors.New("mocked process errors"))

	suite.provider.Start(configs, pingResults)
	suite.exec.AssertExpectations(suite.T())
}

func (suite *WorkerProviderTestSuite) TestTerminateOrphanSsmAgentWorker_Fail() {
	var processes []executor.OsProcess
	configs := make(map[string]*model.WorkerConfig)
	configs[suite.config.Name] = suite.config
	newProcess := &executor.OsProcess{
		Executable: "foo",
	}
	processes = append(processes, *newProcess)
	configs[suite.config.Name] = &model.WorkerConfig{
		Name:       model.SSMAgentWorkerName,
		BinaryName: "foo",
	}
	suite.provider.workerPool[model.SSMAgentWorkerName] = &model.Worker{
		Name:      model.SSMAgentWorkerName,
		Config:    &model.WorkerConfig{},
		Processes: make(map[int]*model.Process),
	}
	suite.provider.workerPool[model.SSMAgentWorkerName].Processes[2] = &model.Process{
		Pid:    2,
		Status: model.Active,
	}

	suite.exec.On("Kill", mock.Anything).Return(errors.New("mocked Kill error"))

	suite.provider.terminateOrphanSsmAgentWorker()
	suite.exec.AssertExpectations(suite.T())
}

func (suite *WorkerProviderTestSuite) TestRunningWorkerProcessCount() {
	configs := map[string]*model.WorkerConfig{suite.config.Name: {Name: suite.config.Name, BinaryName: "ssm-agent-worker"}}
	processes := []executor.OsProcess{
		{Pid: 10, Executable: "ssm-agent-worker", State: "S"},
		{Pid: 11, Executable: "ssm-agent-worker", State: "Z"},
		{Pid: 12, Executable: "amazon-ssm-agent", State: "S"},
	}
	suite.exec.On("Processes").Return(processes, nil).Once()
	assert.Equal(suite.T(), 1, suite.provider.RunningWorkerProcessCount(configs))

	suite.exec.On("Processes").Return(nil, errors.New("no proc")).Once()
	assert.Equal(suite.T(), -1, suite.provider.RunningWorkerProcessCount(configs))
}

func (suite *WorkerProviderTestSuite) TestWaitForWorkersToExit_ChildExits() {
	exited := make(chan struct{})
	suite.provider.workerPool[suite.config.Name] = &model.Worker{
		Name:      suite.config.Name,
		Processes: map[int]*model.Process{1000: {Pid: 1000, Status: model.Active, Exited: exited}},
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(exited)
	}()

	start := time.Now()
	assert.True(suite.T(), suite.provider.WaitForWorkersToExit(5*time.Second))
	assert.Less(suite.T(), time.Since(start), time.Second)
	suite.exec.AssertNotCalled(suite.T(), "IsPidRunning", mock.Anything)
}

func (suite *WorkerProviderTestSuite) TestWaitForWorkersToExit_ChildTimesOut() {
	suite.provider.workerPool[suite.config.Name] = &model.Worker{
		Name:      suite.config.Name,
		Processes: map[int]*model.Process{1000: {Pid: 1000, Status: model.Active, Exited: make(chan struct{})}},
	}

	start := time.Now()
	assert.False(suite.T(), suite.provider.WaitForWorkersToExit(100*time.Millisecond))
	assert.GreaterOrEqual(suite.T(), time.Since(start), 100*time.Millisecond)
}

func (suite *WorkerProviderTestSuite) TestWaitForWorkersToExit_AdoptedProcessPolled() {
	suite.provider.workerPool[suite.config.Name] = &model.Worker{
		Name:      suite.config.Name,
		Processes: map[int]*model.Process{1000: {Pid: 1000, Status: model.Active}},
	}
	suite.exec.On("IsPidRunning", 1000).Return(true, nil).Twice()
	suite.exec.On("IsPidRunning", 1000).Return(false, nil).Once()

	assert.True(suite.T(), suite.provider.WaitForWorkersToExit(5*time.Second))
	suite.exec.AssertExpectations(suite.T())
}

func (suite *WorkerProviderTestSuite) TestWaitForWorkersToExit_NoWorkers() {
	start := time.Now()
	assert.True(suite.T(), suite.provider.WaitForWorkersToExit(5*time.Second))
	assert.Less(suite.T(), time.Since(start), 100*time.Millisecond)
}

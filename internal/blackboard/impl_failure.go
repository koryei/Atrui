package blackboard

func classifyFailure(err error, agentWords, previous string) Failure {
	return Failure{Kind: FailureOther}
}

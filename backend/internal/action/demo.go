package action

import "context"

func verifyEmail(
	_ context.Context,
	_ map[string]string,
	_ string,
) (map[string]string, error) {
	return map[string]string{
		"customer_id": "C17",
	}, nil
}

func simulatePayment(
	_ context.Context,
	_ map[string]string,
	_ string,
) (map[string]string, error) {
	return map[string]string{
		"receipt_id": "P43",
	}, nil
}

func provisionAccount(
	_ context.Context,
	_ map[string]string,
	scenario string,
) (map[string]string, error) {
	if scenario == ScenarioFailProvision {
		return nil, &Failure{
			Code:    "provision_failed",
			Message: "The simulated account provisioning operation failed.",
		}
	}

	return map[string]string{
		"account_id": "A08",
	}, nil
}

func sendWelcome(
	_ context.Context,
	_ map[string]string,
	_ string,
) (map[string]string, error) {
	return map[string]string{
		"notification_id": "N91",
	}, nil
}

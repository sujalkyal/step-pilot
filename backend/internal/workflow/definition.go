package workflow

type Definition struct {
	SchemaVersion int               `json:"schema_version"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	InputFields   map[string]string `json:"input_fields"`
	Steps         []Step            `json:"steps"`
}

type Step struct {
	Key       string            `json:"key"`
	Label     string            `json:"label"`
	Action    string            `json:"action"`
	Operation *string           `json:"operation,omitempty"`
	Inputs    map[string]string `json:"inputs"`
}

func (s Step) OperationName() string {
	if s.Operation == nil {
		return ""
	}

	return *s.Operation
}

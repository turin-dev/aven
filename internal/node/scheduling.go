package node

import (
	"errors"
	"fmt"
	"regexp"
)

// MaxGPUs is the most GPUs one replica may request.
const MaxGPUs = 16

// Scheduling places a service's replicas on particular Kubernetes nodes. Docker nodes do not use it.
type Scheduling struct {
	// NodeSelector requires node labels, for example {"node.kubernetes.io/instance-type": "g5.xlarge"}.
	NodeSelector map[string]string `json:"node_selector,omitempty"`
	// Tolerations let replicas run on tainted nodes, such as dedicated GPU nodes.
	Tolerations []Toleration `json:"tolerations,omitempty"`
}

// Toleration is a Kubernetes toleration: Operator is Equal (the default) or Exists, and Effect is
// empty (any), NoSchedule, PreferNoSchedule or NoExecute.
type Toleration struct {
	Key      string `json:"key,omitempty"`
	Operator string `json:"operator,omitempty"`
	Value    string `json:"value,omitempty"`
	Effect   string `json:"effect,omitempty"`
}

// Empty reports whether s sets nothing.
func (s *Scheduling) Empty() bool {
	return s == nil || (len(s.NodeSelector) == 0 && len(s.Tolerations) == 0)
}

var (
	labelKeyRe   = regexp.MustCompile(`^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)
	labelValueRe = regexp.MustCompile(`^([A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?)?$`)
)

func validLabelKey(key string) bool { return len(key) <= 316 && labelKeyRe.MatchString(key) }

// Validate checks the node labels and tolerations against Kubernetes' formats.
func (s *Scheduling) Validate() error {
	if s == nil {
		return nil
	}
	if len(s.NodeSelector) > 20 || len(s.Tolerations) > 20 {
		return errors.New("scheduling allows at most 20 node_selector labels and 20 tolerations")
	}
	for key, value := range s.NodeSelector {
		if !validLabelKey(key) || !labelValueRe.MatchString(value) {
			return fmt.Errorf("node_selector %q=%q is not a valid Kubernetes label", key, value)
		}
	}
	for _, t := range s.Tolerations {
		switch t.Operator {
		case "", "Equal":
			if t.Key == "" {
				return errors.New("a toleration with operator Equal needs a key")
			}
		case "Exists":
			if t.Value != "" {
				return errors.New("a toleration with operator Exists cannot have a value")
			}
		default:
			return fmt.Errorf("toleration operator %q must be Equal or Exists", t.Operator)
		}
		if t.Key != "" && !validLabelKey(t.Key) {
			return fmt.Errorf("toleration key %q is not a valid Kubernetes label key", t.Key)
		}
		if !labelValueRe.MatchString(t.Value) {
			return fmt.Errorf("toleration value %q is not a valid Kubernetes label value", t.Value)
		}
		switch t.Effect {
		case "", "NoSchedule", "PreferNoSchedule", "NoExecute":
		default:
			return fmt.Errorf("toleration effect %q must be NoSchedule, PreferNoSchedule, NoExecute or empty", t.Effect)
		}
	}
	return nil
}

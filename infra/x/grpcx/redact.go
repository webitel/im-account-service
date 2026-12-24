package grpcx

import (
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	secretField  = "private_key"
	redactedText = "[REDACTED]"
)

// redactMessage returns a copy of msg that is safe to log.
func redactMessage(msg proto.Message) proto.Message {
	clone := proto.Clone(msg)
	redactFields(clone.ProtoReflect())

	return clone
}

func redactFields(msg protoreflect.Message) {
	msg.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case field.IsMap():
			if field.MapValue().Message() != nil {
				value.Map().Range(func(_ protoreflect.MapKey, item protoreflect.Value) bool {
					redactFields(item.Message())

					return true
				})
			}
		case field.IsList():
			if field.Message() == nil {
				break
			}

			for i := range value.List().Len() {
				redactFields(value.List().Get(i).Message())
			}
		case field.Message() != nil:
			redactFields(value.Message())
		case field.Name() == secretField && field.Kind() == protoreflect.StringKind:
			msg.Set(field, protoreflect.ValueOfString(redactedText))
		}

		return true
	})
}

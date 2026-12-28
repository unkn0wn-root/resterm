package grpcx

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestCodecUsesDescriptorResolverForAny(t *testing.T) {
	files, err := filesFromSet(testAnyDescriptorSet(), "build test descriptors")
	if err != nil {
		t.Fatalf("build descriptors: %v", err)
	}

	desc := msgDesc(t, files, "pkg.Wrap")
	msg, err := newCodec(files).unmarshal(
		[]byte(`{"item":{"@type":"type.googleapis.com/pkg.Inner","name":"ok"}}`),
		desc,
	)
	if err != nil {
		t.Fatalf("unmarshal any: %v", err)
	}

	out, err := newCodec(files).marshal(msg)
	if err != nil {
		t.Fatalf("marshal any: %v", err)
	}
	if !strings.Contains(string(out), "type.googleapis.com/pkg.Inner") {
		t.Fatalf("expected any type URL in output, got %s", out)
	}
}

// protojson uses a hash of the binary, so a single build can pass by chance.
func TestCodecSpacing(t *testing.T) {
	msg := func(fields map[string]any) proto.Message {
		out, err := structpb.NewStruct(fields)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, tt := range []struct {
		msg  proto.Message
		want string
	}{
		{msg(nil), "{}"},
		{msg(map[string]any{"list": []any{}, "map": map[string]any{}}), "{\n  \"list\": [],\n  \"map\": {}\n}"},
		{
			msg(map[string]any{"id": 1e21, "name": "Zoë  <b> & \"q\" \u2028", "ok": []any{true, nil}}),
			"{\n  \"id\": 1e+21,\n  \"name\": \"Zoë  <b> & \\\"q\\\" \u2028\",\n" +
				"  \"ok\": [\n    true,\n    null\n  ]\n}",
		},
		{wrapperspb.Int64(9007199254740993), `"9007199254740993"`},
	} {
		got, err := newCodec(nil).marshal(tt.msg)
		if err != nil || string(got) != tt.want {
			t.Errorf("marshal(%v) = %q, %v, want %q", tt.msg, got, err, tt.want)
		}
	}
}

func msgDesc(
	t *testing.T,
	files *protoregistry.Files,
	name protoreflect.FullName,
) protoreflect.MessageDescriptor {
	t.Helper()

	desc, err := files.FindDescriptorByName(name)
	if err != nil {
		t.Fatalf("find descriptor: %v", err)
	}
	msg, ok := desc.(protoreflect.MessageDescriptor)
	if !ok {
		t.Fatalf("%s is not a message", name)
	}
	return msg
}

func testAnyDescriptorSet() *descriptorpb.FileDescriptorSet {
	return &descriptorpb.FileDescriptorSet{
		File: []*descriptorpb.FileDescriptorProto{
			protoreflectFile(anypb.File_google_protobuf_any_proto),
			{
				Name:       proto.String("any_test.proto"),
				Package:    proto.String("pkg"),
				Syntax:     proto.String("proto3"),
				Dependency: []string{"google/protobuf/any.proto"},
				MessageType: []*descriptorpb.DescriptorProto{
					{
						Name: proto.String("Inner"),
						Field: []*descriptorpb.FieldDescriptorProto{
							{
								Name:     proto.String("name"),
								JsonName: proto.String("name"),
								Number:   proto.Int32(1),
								Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
								Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
							},
						},
					},
					{
						Name: proto.String("Wrap"),
						Field: []*descriptorpb.FieldDescriptorProto{
							{
								Name:     proto.String("item"),
								JsonName: proto.String("item"),
								Number:   proto.Int32(1),
								Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
								Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
								TypeName: proto.String(".google.protobuf.Any"),
							},
						},
					},
				},
			},
		},
	}
}

func protoreflectFile(fd protoreflect.FileDescriptor) *descriptorpb.FileDescriptorProto {
	return protodesc.ToFileDescriptorProto(fd)
}

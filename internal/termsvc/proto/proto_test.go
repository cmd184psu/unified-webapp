package proto

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestProtocolVersion(t *testing.T) {
	if ProtocolVersion != 1 {
		t.Fatalf("ProtocolVersion = %d, want 1", ProtocolVersion)
	}
}

func roundTripCreateRequest(t *testing.T, in CreateRequest) {
	t.Helper()
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out CreateRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	inB, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal(in again): %v", err)
	}
	outB, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal(out): %v", err)
	}
	if !bytes.Equal(inB, outB) {
		t.Fatalf("round-trip mismatch:\n got %#v\nwant %#v", out, in)
	}
}

func TestCreateRoundTrip(t *testing.T) {
	roundTripCreateRequest(t, CreateRequest{Version: ProtocolVersion, Spec: Spec{Name: "s", Dir: "/tmp", Argv: []string{"sh"}, Env: []string{"A=1"}, Tags: map[string]string{"k": "v"}, Home: "/home", Cols: 80, Rows: 24}})
	in := CreateReply{}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out CreateReply
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
}

func TestListRoundTrip(t *testing.T) {
	in := ListRequest{Version: ProtocolVersion, Prefix: "p"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out ListRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("ListRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := ListReply{Sessions: []string{"a", "b"}}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut ListReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
	inB, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	outB, err := json.Marshal(replyOut)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(inB, outB) {
		t.Fatalf("ListReply mismatch: got %#v, want %#v", replyOut, reply)
	}
}

func TestHasRoundTrip(t *testing.T) {
	in := HasRequest{Version: ProtocolVersion, Name: "s"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out HasRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("HasRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := HasReply{Has: true}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut HasReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
	if reply != replyOut {
		t.Fatalf("HasReply mismatch: got %#v, want %#v", replyOut, reply)
	}
}

func TestDeadRoundTrip(t *testing.T) {
	in := DeadRequest{Version: ProtocolVersion, Name: "s"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out DeadRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("DeadRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := DeadReply{Dead: true}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut DeadReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
	if reply != replyOut {
		t.Fatalf("DeadReply mismatch: got %#v, want %#v", replyOut, reply)
	}
}

func TestTagRoundTrip(t *testing.T) {
	in := TagRequest{Version: ProtocolVersion, Name: "s", Key: "k"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out TagRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("TagRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := TagReply{Value: "v"}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut TagReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
	if reply != replyOut {
		t.Fatalf("TagReply mismatch: got %#v, want %#v", replyOut, reply)
	}
}

func TestKillRoundTrip(t *testing.T) {
	in := KillRequest{Version: ProtocolVersion, Name: "s"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out KillRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("KillRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := KillReply{}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut KillReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
}

func TestSendTextRoundTrip(t *testing.T) {
	in := SendTextRequest{Version: ProtocolVersion, Name: "s", Text: "hi"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out SendTextRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("SendTextRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := SendTextReply{}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut SendTextReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
}

func TestSendKeysRoundTrip(t *testing.T) {
	in := SendKeysRequest{Version: ProtocolVersion, Name: "s", Keys: []string{"Enter", "C-c"}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out SendKeysRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	inB, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	outB, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(inB, outB) {
		t.Fatalf("SendKeysRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := SendKeysReply{}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut SendKeysReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureRoundTrip(t *testing.T) {
	in := CaptureRequest{Version: ProtocolVersion, Name: "s", History: 10}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out CaptureRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("CaptureRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := CaptureReply{Screen: "out"}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut CaptureReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
	if reply != replyOut {
		t.Fatalf("CaptureReply mismatch: got %#v, want %#v", replyOut, reply)
	}
}

func TestResizeRoundTrip(t *testing.T) {
	in := ResizeRequest{Version: ProtocolVersion, Name: "s", Cols: 100, Rows: 30}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out ResizeRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("ResizeRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := ResizeReply{}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut ResizeReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
}

func TestAttachRoundTrip(t *testing.T) {
	in := AttachRequest{Version: ProtocolVersion, Name: "s", Cols: 80, Rows: 24, History: 5}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out AttachRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	inB, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	outB, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(inB, outB) {
		t.Fatalf("AttachRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := AttachReply{}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut AttachReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
}

func TestAttachHeaderOneLine(t *testing.T) {
	h := AttachHeader{Version: ProtocolVersion, Name: "s", Cols: 80, Rows: 24, History: 5}
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(h); err != nil {
		t.Fatalf("encode: %v", err)
	}
	encoded := buf.Bytes()
	if !bytes.HasSuffix(encoded, []byte("\n")) {
		t.Fatalf("attach header encoding does not end with a line terminator: %q", string(encoded))
	}
	if bytes.Contains(bytes.TrimSuffix(encoded, []byte("\n")), []byte("\n")) {
		t.Fatalf("attach header contains an embedded newline: %q", string(encoded))
	}
	var out AttachHeader
	if err := json.Unmarshal(bytes.TrimSuffix(encoded, []byte("\n")), &out); err != nil {
		t.Fatalf("attach header decode: %v", err)
	}
	if out.Version != h.Version || out.Name != h.Name || out.Cols != h.Cols || out.Rows != h.Rows || out.History != h.History {
		t.Fatalf("attach header round-trip mismatch: got %#v, want %#v", out, h)
	}
}

func TestURLsRoundTrip(t *testing.T) {
	in := URLsRequest{Version: ProtocolVersion, Name: "s", History: 5}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out URLsRequest
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if in != out {
		t.Fatalf("URLsRequest mismatch: got %#v, want %#v", out, in)
	}
	reply := URLsReply{URLs: []string{"https://example.com"}}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var replyOut URLsReply
	if err := json.Unmarshal(b, &replyOut); err != nil {
		t.Fatal(err)
	}
	inB, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	outB, err := json.Marshal(replyOut)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(inB, outB) {
		t.Fatalf("URLsReply mismatch: got %#v, want %#v", replyOut, reply)
	}
}

func TestErrNoSession(t *testing.T) {
	if ErrNoSession == nil || ErrNoSession.Error() == "" {
		t.Fatal("ErrNoSession must be non-nil")
	}
}

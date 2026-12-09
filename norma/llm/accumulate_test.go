// Ported from sharenjun/ARTEX-main@cf084b8 norma/llm/accumulate.go 的行为断言（B1）：
// thinking 签名分多帧到达时必须拼接而不是覆盖；只有签名没有思考文本时也要保留该块。
package llm

import "testing"

func TestAccumulatorConcatenatesThinkingSignatureFrames(t *testing.T) {
	var acc Accumulator
	acc.Add(StreamEvent{Type: SEMessageStart})
	acc.Add(StreamEvent{Type: SEThinkingDelta, Text: "先看响应头"})
	acc.Add(StreamEvent{Type: SEThinkingSignature, Text: "sig-part-1"})
	acc.Add(StreamEvent{Type: SEThinkingSignature, Text: "sig-part-2"})
	acc.Add(StreamEvent{Type: SEMessageStop})

	msg := acc.Message()
	if len(msg.Content) != 1 || msg.Content[0].Type != BlockThinking {
		t.Fatalf("content=%+v", msg.Content)
	}
	if msg.Content[0].Thinking != "先看响应头" {
		t.Fatalf("thinking=%q", msg.Content[0].Thinking)
	}
	if msg.Content[0].Signature != "sig-part-1sig-part-2" {
		t.Fatalf("signature=%q（多帧签名被覆盖）", msg.Content[0].Signature)
	}
}

func TestAccumulatorKeepsSignatureOnlyThinkingBlock(t *testing.T) {
	var acc Accumulator
	acc.Add(StreamEvent{Type: SEMessageStart})
	acc.Add(StreamEvent{Type: SEThinkingSignature, Text: "sig-only"})
	acc.Add(StreamEvent{Type: SEMessageStop})

	msg := acc.Message()
	if len(msg.Content) != 1 || msg.Content[0].Type != BlockThinking || msg.Content[0].Signature != "sig-only" {
		t.Fatalf("仅签名的思考块被丢弃: %+v", msg.Content)
	}
}

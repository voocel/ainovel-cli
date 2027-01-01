package capability

import "testing"

func TestRepairAdviceNeedsVerbatimEvidence(t *testing.T) {
	const text = "她把没写完的信塞进口袋。"
	advice := RepairAdvice{Quote: "没写完的信", Reason: "信还没有寄出", Suggestion: "补上寄信的动作"}
	if err := advice.check(text); err != nil {
		t.Fatal(err)
	}
	advice.Quote = "她寄出了信"
	if advice.check(text) == nil {
		t.Fatal("不能引用正文中没有的情节")
	}
}

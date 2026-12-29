package repo

import (
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestRepoUpdateLookAfterFlags_Sessions_AC561905(t *testing.T) {
	t.Parallel()
	cmd := repoUpdateSubcommand(t)
	if err := cmd.Flags().Parse([]string{"--look-after-prs", "12,#15"}); err != nil {
		t.Fatal(err)
	}
	got, err := lookAfterFromFlags(cmd, &pb.LookAfterPRs{Choice: pb.LookAfterChoice_LOOK_AFTER_CHOICE_ALL, ShouldFix: true})
	want := &pb.LookAfterPRs{Choice: pb.LookAfterChoice_LOOK_AFTER_CHOICE_CHOSEN, ChosenPrNumbers: []int32{12, 15}, ShouldFix: true}
	if err != nil || !proto.Equal(got, want) {
		t.Fatalf("lookAfterFromFlags = %v, %v; want %v", got, err, want)
	}
	if text := lookAfterText(got); text != "#12, #15 (fix)" {
		t.Errorf("shown as %q", text)
	}
}

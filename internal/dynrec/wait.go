package dynrec

import (
	"context"
	"strconv"
	"time"
)

// Chu kỳ và tổng thời gian tối đa lượt nền chờ cây chính đứng yên và sạch (WaitQuiet).
const (
	quietPoll   = 30 * time.Second
	quietBudget = 30 * time.Minute
)

// quietWaiter chờ bản checkout đứng yên: hai lần xem liên tiếp cách nhau poll đều sạch và cùng khoá (HEAD + reflog).
type quietWaiter struct {
	poll, left time.Duration // left: thời gian chờ còn lại, tính chung cho mọi lần gọi
	probe      func(context.Context) (key string, clean bool)
	sleep      func(context.Context, time.Duration) error
}

func (w *quietWaiter) wait(ctx context.Context) bool {
	key, clean := w.probe(ctx)
	for w.left >= w.poll {
		if w.sleep(ctx, w.poll) != nil {
			return false
		}
		w.left -= w.poll
		k, c := w.probe(ctx)
		if clean && c && k == key {
			return true
		}
		key, clean = k, c
	}
	return false
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// QuietWaiter trả hàm `clean` cho RecordFollowing của lượt nền: chặn tới khi cây ở root đứng yên và sạch (xem mỗi 30 s, tổng cộng tối đa
// 30 phút cho mọi lần gọi), false khi hết hạn hoặc ctx bị huỷ. Được gọi giữa hai vòng ghi, khi Record đã nhả khoá: `bint test record` tay
// chạy được trong lúc chờ (lượt nền sau đó gặp ErrBusy thì thôi, hoặc thấy bản ghi đã mới).
func QuietWaiter(root string) func(context.Context) bool {
	w := &quietWaiter{poll: quietPoll, left: quietBudget, sleep: sleepCtx,
		probe: func(ctx context.Context) (string, bool) {
			c, err := readHead(ctx, root)
			if err != nil {
				return "", false
			}
			return c.head + " " + strconv.FormatInt(c.reflog, 10), !dirtyStatus(c.status)
		}}
	return w.wait
}

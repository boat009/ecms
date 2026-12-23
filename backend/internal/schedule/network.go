package schedule

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// link คือความสัมพันธ์จากงานก่อนหน้า pred เป็นลำดับในรายการ เริ่มที่ 0
type link struct {
	pred int
	kind string
	lag  int
}

// span คือช่วงวันของงานนับเป็นเลขวัน end เป็นวันถัดจากวันสุดท้าย ระยะเวลาจึงเท่ากับ end - start
type span struct{ start, end int }

func dayNumber(date string) int {
	t, _ := time.Parse(time.DateOnly, date)
	return int(t.Unix() / 86400)
}

const maxLag = 3650

var linkFormat = regexp.MustCompile(`^(\d{1,5})\s*(FS|SS|FF|SF)?\s*(?:([+-])\s*(\d{1,4})\s*(?:D|DAYS?|วัน)?)?$`)

// parseLinks อ่านรูปแบบเดียวกับ Microsoft Project เช่น "3, 5SS+2" หมายถึงเริ่มหลังงาน 3 เสร็จ และเริ่มหลังงาน 5 เริ่มไปแล้ว 2 วัน
func parseLinks(text string, self, count int) ([]link, string) {
	var links []link
	seen := map[int]bool{}
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' }) {
		part = strings.ToUpper(strings.TrimSpace(part))
		if part == "" {
			continue
		}
		m := linkFormat.FindStringSubmatch(part)
		if m == nil {
			return nil, "งานก่อนหน้า " + part + " ไม่ถูกรูปแบบ ตัวอย่าง 3 หรือ 5SS+2"
		}
		no, _ := strconv.Atoi(m[1])
		switch {
		case no < 1 || no > count:
			return nil, fmt.Sprintf("ไม่มีงานลำดับที่ %d", no)
		case no-1 == self:
			return nil, "อ้างถึงตัวเองเป็นงานก่อนหน้าไม่ได้"
		case seen[no]:
			return nil, fmt.Sprintf("อ้างงานลำดับที่ %d ซ้ำ", no)
		}
		seen[no] = true
		l := link{pred: no - 1, kind: m[2]}
		if l.kind == "" {
			l.kind = "FS"
		}
		l.lag, _ = strconv.Atoi(m[4])
		if l.lag > maxLag {
			return nil, "ระยะเว้นยาวเกินไป"
		}
		if m[3] == "-" {
			l.lag = -l.lag
		}
		links = append(links, l)
	}
	return links, ""
}

func (l link) String() string {
	s := strconv.Itoa(l.pred + 1)
	if l.kind != "FS" || l.lag != 0 {
		s += l.kind
	}
	if l.lag != 0 {
		s += fmt.Sprintf("%+d", l.lag)
	}
	return s
}

// earliest คือวันเริ่มเร็วที่สุดของงานตามความสัมพันธ์
func (l link) earliest(pred span, duration int) int {
	switch l.kind {
	case "SS":
		return pred.start + l.lag
	case "FF":
		return pred.end + l.lag - duration
	case "SF":
		return pred.start + l.lag - duration
	default:
		return pred.end + l.lag
	}
}

// latestEnd คือวันจบช้าที่สุดของงานก่อนหน้า ที่ไม่ทำให้งานถัดไปเลื่อนจากช่วงช้าที่สุดของมัน
func (l link) latestEnd(next span, duration int) int {
	switch l.kind {
	case "SS":
		return next.start - l.lag + duration
	case "FF":
		return next.end - l.lag
	case "SF":
		return next.end - l.lag + duration
	default:
		return next.start - l.lag
	}
}

// criticalPath คืนงานที่ไม่มีเวลาเผื่อ คือเลื่อนหนึ่งวันแล้ววันจบโครงการเลื่อนตาม นับตามวันปฏิทิน
// ok เป็นเท็จเมื่อความสัมพันธ์วนกลับ
func criticalPath(spans []span, links [][]link) (critical []bool, ok bool) {
	n := len(spans)
	pending := make([]int, n) // จำนวนงานถัดไปที่ยังไม่ได้คำนวณ
	finish := 0
	for i, s := range spans {
		finish = max(finish, s.end)
		for _, l := range links[i] {
			pending[l.pred]++
		}
	}
	latest := make([]int, n)
	var queue []int
	for i := range spans {
		latest[i] = finish
		if pending[i] == 0 {
			queue = append(queue, i)
		}
	}
	critical = make([]bool, n)
	for done := 0; done < len(queue); done++ {
		i := queue[done]
		duration := spans[i].end - spans[i].start
		critical[i] = latest[i] <= spans[i].end
		window := span{latest[i] - duration, latest[i]}
		for _, l := range links[i] {
			latest[l.pred] = min(latest[l.pred], l.latestEnd(window, spans[l.pred].end-spans[l.pred].start))
			if pending[l.pred]--; pending[l.pred] == 0 {
				queue = append(queue, l.pred)
			}
		}
	}
	return critical, len(queue) == n
}

package model

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

// UncategorizedModule là nhãn gom nhóm cho các công việc chưa nhập Module.
const UncategorizedModule = "Chưa phân loại"

// StatusSummary thống kê số lượng và tỷ lệ phần trăm cho từng trạng thái.
type StatusSummary struct {
	Status  Status
	Count   int
	Percent float64
}

// ModuleStatusRow biểu diễn một dòng trong ma trận thống kê Module × Status.
type ModuleStatusRow struct {
	Module        string
	IsEmpty       bool
	Counts        map[Status]int
	Total         int
	Done          int
	CompletionPct float64
}

// CountOf trả về số lượng công việc ở trạng thái st của module này.
func (r ModuleStatusRow) CountOf(st Status) int {
	return r.Counts[st]
}

// DashboardStats chứa số liệu KPI tổng quan, phân bổ theo Status và ma trận Module × Status.
type DashboardStats struct {
	TotalTasks        int
	TotalModules      int
	TotalDepartments  int
	NewCount          int
	InProgressCount   int
	WaitingCount      int
	PendingCount      int
	DoneCount         int
	CancelCount       int
	ActiveCount       int
	WaitingHoldCount  int
	CompletionRatePct float64
	ByStatus          []StatusSummary
	ByModule          []ModuleStatusRow
}

func roundPercent(part, total int) float64 {
	if total <= 0 || part <= 0 {
		return 0
	}
	return math.Round((float64(part)*1000)/float64(total)) / 10
}

// BuildDashboardStats tổng hợp số liệu thống kê thuần túy từ danh sách công việc.
// Gom nhóm Module không phân biệt hoa thường (khớp hành vi bộ lọc tiếng Việt)
// và gom các công việc không có Module vào "Chưa phân loại" (xếp cuối bảng).
func BuildDashboardStats(tasks []Task) DashboardStats {
	statuses := AllStatus()
	statusCounts := make(map[Status]int, len(statuses))
	departments := make(map[string]struct{})

	type moduleBucket struct {
		label   string
		isEmpty bool
		counts  map[Status]int
		total   int
	}
	moduleBuckets := make(map[string]*moduleBucket)
	var uncategorized *moduleBucket

	for _, t := range tasks {
		statusCounts[t.Status]++

		if dep := strings.TrimSpace(t.Department); dep != "" {
			departments[strings.ToLower(dep)] = struct{}{}
		}

		mod := strings.TrimSpace(t.Module)
		var b *moduleBucket
		if mod == "" {
			if uncategorized == nil {
				uncategorized = &moduleBucket{
					label:   UncategorizedModule,
					isEmpty: true,
					counts:  make(map[Status]int, len(statuses)),
				}
			}
			b = uncategorized
		} else {
			key := strings.ToLower(mod)
			b = moduleBuckets[key]
			if b == nil {
				b = &moduleBucket{
					label:  mod,
					counts: make(map[Status]int, len(statuses)),
				}
				moduleBuckets[key] = b
			} else if mod < b.label {
				// Ưu tiên nhãn viết hoa chuẩn ("Kế Toán" thay vì "kế toán") bất kể thứ tự truy vấn.
				b.label = mod
			}
		}
		b.counts[t.Status]++
		b.total++
	}

	total := len(tasks)
	byStatus := make([]StatusSummary, 0, len(statuses))
	for _, st := range statuses {
		c := statusCounts[st]
		byStatus = append(byStatus, StatusSummary{
			Status:  st,
			Count:   c,
			Percent: roundPercent(c, total),
		})
	}

	byModule := make([]ModuleStatusRow, 0, len(moduleBuckets)+1)
	for _, b := range moduleBuckets {
		done := b.counts[StatusDone]
		byModule = append(byModule, ModuleStatusRow{
			Module:        b.label,
			IsEmpty:       false,
			Counts:        b.counts,
			Total:         b.total,
			Done:          done,
			CompletionPct: roundPercent(done, b.total),
		})
	}
	slices.SortFunc(byModule, func(a, b ModuleStatusRow) int {
		if c := cmp.Compare(b.Total, a.Total); c != 0 {
			return c
		}
		return cmp.Compare(strings.ToLower(a.Module), strings.ToLower(b.Module))
	})

	if uncategorized != nil {
		done := uncategorized.counts[StatusDone]
		byModule = append(byModule, ModuleStatusRow{
			Module:        uncategorized.label,
			IsEmpty:       true,
			Counts:        uncategorized.counts,
			Total:         uncategorized.total,
			Done:          done,
			CompletionPct: roundPercent(done, uncategorized.total),
		})
	}

	newCnt := statusCounts[StatusNew]
	inProgCnt := statusCounts[StatusInProgress]
	waitCnt := statusCounts[StatusWaiting]
	pendCnt := statusCounts[StatusPending]
	doneCnt := statusCounts[StatusDone]
	cancelCnt := statusCounts[StatusCancel]

	return DashboardStats{
		TotalTasks:        total,
		TotalModules:      len(moduleBuckets),
		TotalDepartments:  len(departments),
		NewCount:          newCnt,
		InProgressCount:   inProgCnt,
		WaitingCount:      waitCnt,
		PendingCount:      pendCnt,
		DoneCount:         doneCnt,
		CancelCount:       cancelCnt,
		ActiveCount:       newCnt + inProgCnt,
		WaitingHoldCount:  waitCnt + pendCnt,
		CompletionRatePct: roundPercent(doneCnt, total),
		ByStatus:          byStatus,
		ByModule:          byModule,
	}
}

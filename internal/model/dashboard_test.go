package model

import "testing"

func TestBuildDashboardStats_Empty(t *testing.T) {
	stats := BuildDashboardStats(nil)

	if stats.TotalTasks != 0 || stats.TotalModules != 0 || stats.TotalDepartments != 0 {
		t.Errorf("tổng số khi rỗng phải bằng 0: %+v", stats)
	}
	if stats.CompletionRatePct != 0 {
		t.Errorf("CompletionRatePct = %v; mong muốn 0", stats.CompletionRatePct)
	}
	if len(stats.ByStatus) != len(AllStatus()) {
		t.Fatalf("len(ByStatus) = %d; mong muốn đủ %d trạng thái", len(stats.ByStatus), len(AllStatus()))
	}
	for _, s := range stats.ByStatus {
		if s.Count != 0 || s.Percent != 0 {
			t.Errorf("trạng thái %q khi rỗng phải là 0: %+v", s.Status, s)
		}
	}
	if len(stats.ByModule) != 0 {
		t.Errorf("len(ByModule) = %d; mong muốn 0", len(stats.ByModule))
	}
}

func TestBuildDashboardStats_GroupingVietnameseAndPercentages(t *testing.T) {
	tasks := []Task{
		{ID: "2026.12.30.001", Module: "Kế Toán", Department: "Phòng Tài Chính", Status: StatusDone},
		{ID: "2026.12.30.002", Module: "  kế toán  ", Department: "phòng tài chính", Status: StatusInProgress},
		{ID: "2026.12.30.003", Module: "Kế Toán", Department: "Phòng Nhân Sự", Status: StatusDone},
		{ID: "2026.12.30.004", Module: "Quản Lý Kho", Department: "Phòng Vận Hành", Status: StatusNew},
		{ID: "2026.12.30.005", Module: "Quản Lý Kho", Department: "", Status: StatusWaiting},
		{ID: "2026.12.30.006", Module: "   ", Department: "Phòng Nhân Sự", Status: StatusPending},
		{ID: "2026.12.30.007", Module: "", Department: "Phòng Nhân Sự", Status: StatusCancel},
		{ID: "2026.12.30.008", Module: "Bán Hàng", Department: "Phòng Kinh Doanh", Status: StatusDone},
	}

	stats := BuildDashboardStats(tasks)

	if stats.TotalTasks != 8 {
		t.Errorf("TotalTasks = %d; mong muốn 8", stats.TotalTasks)
	}
	// 3 module có tên: Kế Toán, Quản Lý Kho, Bán Hàng (không tính nhóm rỗng)
	if stats.TotalModules != 3 {
		t.Errorf("TotalModules = %d; mong muốn 3", stats.TotalModules)
	}
	// 4 phòng ban không trùng hoa thường: Tài Chính, Nhân Sự, Vận Hành, Kinh Doanh
	if stats.TotalDepartments != 4 {
		t.Errorf("TotalDepartments = %d; mong muốn 4", stats.TotalDepartments)
	}
	if stats.NewCount != 1 || stats.InProgressCount != 1 || stats.WaitingCount != 1 ||
		stats.PendingCount != 1 || stats.DoneCount != 3 || stats.CancelCount != 1 {
		t.Errorf("đếm từng trạng thái sai: %+v", stats)
	}
	if stats.ActiveCount != 2 || stats.WaitingHoldCount != 2 {
		t.Errorf("ActiveCount=%d WaitingHoldCount=%d; mong muốn (2, 2)", stats.ActiveCount, stats.WaitingHoldCount)
	}
	// 3/8 = 37.5%
	if stats.CompletionRatePct != 37.5 {
		t.Errorf("CompletionRatePct = %v; mong muốn 37.5", stats.CompletionRatePct)
	}

	// Kiểm tra thứ tự hàng ByModule: tổng giảm dần (Kế Toán 3 -> Quản Lý Kho 2 -> Bán Hàng 1 -> Chưa phân loại 2 luôn ở cuối).
	if len(stats.ByModule) != 4 {
		t.Fatalf("len(ByModule) = %d; mong muốn 4", len(stats.ByModule))
	}
	if stats.ByModule[0].Module != "Kế Toán" || stats.ByModule[0].Total != 3 || stats.ByModule[0].Done != 2 || stats.ByModule[0].CompletionPct != 66.7 {
		t.Errorf("hàng 0 = %+v; mong muốn Kế Toán (total=3, done=2, pct=66.7)", stats.ByModule[0])
	}
	if stats.ByModule[0].CountOf(StatusInProgress) != 1 {
		t.Errorf("Kế Toán In Progress = %d; mong muốn 1", stats.ByModule[0].CountOf(StatusInProgress))
	}
	if stats.ByModule[1].Module != "Quản Lý Kho" || stats.ByModule[1].Total != 2 {
		t.Errorf("hàng 1 = %+v; mong muốn Quản Lý Kho (total=2)", stats.ByModule[1])
	}
	if stats.ByModule[2].Module != "Bán Hàng" || stats.ByModule[2].Total != 1 || stats.ByModule[2].CompletionPct != 100 {
		t.Errorf("hàng 2 = %+v; mong muốn Bán Hàng (total=1, pct=100)", stats.ByModule[2])
	}
	last := stats.ByModule[3]
	if last.Module != UncategorizedModule || !last.IsEmpty || last.Total != 2 ||
		last.CountOf(StatusPending) != 1 || last.CountOf(StatusCancel) != 1 {
		t.Errorf("hàng cuối = %+v; mong muốn %q (IsEmpty=true, total=2)", last, UncategorizedModule)
	}
}

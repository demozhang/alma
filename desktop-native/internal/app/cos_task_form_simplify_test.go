package app

// 折叠区只属于当前这次查看：收起浮层、重新打开、重算或换车型后必须恢复默认隐藏；
// 收起即结束这一单，下次点「建单」从空白新单开始，不带上一次的说明/不可派名单/输入。
import "testing"

func TestCosTaskFormFoldStateFollowsLifecycle(t *testing.T) {
	cosTaskFormTestReset(t)
	st := cosTaskFormGet()
	st.selected = map[int]string{}
	st.vehiclePicker = 1
	st.showPlanDetails = true
	st.showBlockedVehicles = true

	// 改选车辆只收起车辆选择器；正在看的测算说明保持展开，避免勾车时页面跳动。
	cosTaskFormSelectVehicle(st, 1, "X6T0001")
	if st.selected[1] != "X6T0001" || st.vehiclePicker != 0 || st.showBlockedVehicles || !st.showPlanDetails {
		t.Fatalf("改选车辆后的折叠状态不对：selected=%v picker=%d blocked=%v details=%v", st.selected, st.vehiclePicker, st.showBlockedVehicles, st.showPlanDetails)
	}

	// 输入变化导致预览失效时，两块折叠区都回到默认隐藏。
	cosTaskFormInvalidatePlan(st)
	if st.showPlanDetails || st.showBlockedVehicles || st.plan != nil || st.batchID != "" {
		t.Fatalf("测算失效后应重置折叠区：details=%v blocked=%v plan=%v batch=%q", st.showPlanDetails, st.showBlockedVehicles, st.plan, st.batchID)
	}

	st.showPlanDetails = true
	st.showBlockedVehicles = true
	cosTaskFormClose(st)
	if st.showPlanDetails || st.showBlockedVehicles || st.open {
		t.Fatalf("收起浮层后不应保留手动展开状态：details=%v blocked=%v open=%v", st.showPlanDetails, st.showBlockedVehicles, st.open)
	}
}

func TestCosTaskFormOpenStartsFreshForm(t *testing.T) {
	cosTaskFormTestReset(t)
	f := newCosTaskFormFixture(t)
	panel := f.panel("ops")
	a := &App{}
	st := cosTaskFormGet()
	st.tenant = "TEN-TF-UVD"
	st.text = "FN4 辆"
	st.rows = []cosTaskFormRow{{Site: "316FN", Quantity: 1}}
	st.vehiclePicker = 2
	st.showPlanDetails = true
	st.showBlockedVehicles = true
	cosTaskFormClose(st)
	a.cosTaskFormOpen(panel)
	if !st.open || st.vehiclePicker != 0 || st.showPlanDetails || st.showBlockedVehicles {
		t.Fatalf("重新打开表单应回到默认折叠：open=%v picker=%d details=%v blocked=%v", st.open, st.vehiclePicker, st.showPlanDetails, st.showBlockedVehicles)
	}
	if st.text != "" || len(st.rows) != 1 || st.rows[0].Site != "" || st.rows[0].Quantity != 1 {
		t.Fatalf("重新点建单应是空白新单，不带上一单输入：text=%q rows=%+v", st.text, st.rows)
	}
	cosTaskFormWait(t, "站点目录加载", func() bool { return !st.catalogLoading })
}

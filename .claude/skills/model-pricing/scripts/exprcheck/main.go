// exprcheck 用项目自带的计费引擎校验一批模型表达式，并反算各档位的单价。
//
// 用法（在 tokenfunc 仓库根目录执行）：
//
//	go run ./.claude/skills/model-pricing/scripts/exprcheck <plan.json> [--len 1000,200000,300000]
//
// plan.json 是 {"模型名": "表达式"}。对每个表达式：
//  1. 调用 billing_setting.SmokeTestExpr（和后台保存时同一套校验）；
//  2. 在每个探测上下文长度下，把单个变量设为 100 万 token、其余为 0 求值，
//     得到该变量的 USD/百万 token 单价，并打印命中的档位名。
//
// 注意：含 hour()/weekday() 等时间函数的表达式只按当前时刻求值，其他时段的档位要人工核对。
package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
)

func main() {
	lens := flag.String("len", "1000,32769,131073,200001,262145,272001,1000001", "探测的上下文长度（逗号分隔）")
	flag.Parse()
	// flag 包遇到第一个非 flag 参数就停止解析，文件名后面的 --len 要再解析一次
	planPath := flag.Arg(0)
	if flag.NArg() > 1 {
		_ = flag.CommandLine.Parse(flag.Args()[1:])
	}
	if planPath == "" || flag.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "用法: exprcheck <plan.json> [--len 1000,200000]")
		os.Exit(2)
	}
	raw, err := os.ReadFile(planPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	plan := map[string]string{}
	if err := common.Unmarshal(raw, &plan); err != nil {
		fmt.Fprintln(os.Stderr, "plan.json 解析失败:", err)
		os.Exit(2)
	}

	var probeLens []float64
	for s := range strings.SplitSeq(*lens, ",") {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			fmt.Fprintln(os.Stderr, "--len 非法:", s)
			os.Exit(2)
		}
		probeLens = append(probeLens, v)
	}

	// 每个变量单独置 100 万 token，得到 USD/百万 token 单价
	vars := []struct {
		name string
		set  func(*billingexpr.TokenParams)
	}{
		{"p", func(t *billingexpr.TokenParams) { t.P = 1e6 }},
		{"c", func(t *billingexpr.TokenParams) { t.C = 1e6 }},
		{"cr", func(t *billingexpr.TokenParams) { t.CR = 1e6 }},
		{"cc", func(t *billingexpr.TokenParams) { t.CC = 1e6 }},
		{"cc1h", func(t *billingexpr.TokenParams) { t.CC1h = 1e6 }},
		{"cc12h", func(t *billingexpr.TokenParams) { t.CC12h = 1e6 }},
		{"img", func(t *billingexpr.TokenParams) { t.Img = 1e6 }},
		{"img_cr", func(t *billingexpr.TokenParams) { t.ImgCR = 1e6 }},
		{"img_o", func(t *billingexpr.TokenParams) { t.ImgO = 1e6 }},
		{"ai", func(t *billingexpr.TokenParams) { t.AI = 1e6 }},
		{"ao", func(t *billingexpr.TokenParams) { t.AO = 1e6 }},
	}

	models := make([]string, 0, len(plan))
	for m := range plan {
		models = append(models, m)
	}
	slices.Sort(models)

	failed := false
	for _, m := range models {
		expr := plan[m]
		if err := billing_setting.SmokeTestExpr(expr); err != nil {
			fmt.Printf("✗ %s 校验失败: %v\n", m, err)
			failed = true
			continue
		}
		fmt.Printf("✓ %s\n", m)
		lastLine := ""
		for _, l := range probeLens {
			var parts []string
			// 全零求值得到按次价（fixed），各变量单价扣掉这部分
			base, baseTrace, err := billingexpr.RunExpr(expr, billingexpr.TokenParams{Len: l})
			if err != nil {
				fmt.Printf("    len=%.0f 求值失败: %v\n", l, err)
				failed = true
				continue
			}
			tier := baseTrace.MatchedTier
			if base != 0 {
				parts = append(parts, fmt.Sprintf("fixed=$%g/次", base/1e6))
			}
			for _, v := range vars {
				params := billingexpr.TokenParams{Len: l}
				v.set(&params)
				cost, _, err := billingexpr.RunExpr(expr, params)
				if err != nil {
					fmt.Printf("    len=%.0f %s 求值失败: %v\n", l, v.name, err)
					failed = true
					continue
				}
				if cost != base {
					parts = append(parts, fmt.Sprintf("%s=%g", v.name, (cost-base)/1e6))
				}
			}
			line := fmt.Sprintf("[%s] %s", tier, strings.Join(parts, " "))
			// 相邻探测点结果相同就不重复打印
			if line != lastLine {
				fmt.Printf("    len≥%-8.0f %s\n", l, line)
				lastLine = line
			}
		}
	}
	if failed {
		os.Exit(1)
	}
}

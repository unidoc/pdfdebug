//go:build guimcp && !windows

package guimcp_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOpenFixtureFromTheCommandLine(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux delivers cold-start command-line files to the app; macOS opens nothing from argv")
	}
	a := launch(t, fixture(t, "minimal.pdf"))
	a.waitFor("a document tab for minimal.pdf", func() bool { return containsName(a.tabNames(), "minimal.pdf") })
}

func TestOpenFixturesThroughASecondLaunch(t *testing.T) {
	a := launch(t)
	if a.count(`[data-testid="empty-state"]`) == 0 {
		t.Fatal("a fresh instance does not show the empty state")
	}
	a.openFixtures("minimal.pdf", "multipage.pdf")
	names := a.tabNames()
	if len(names) != 2 {
		t.Errorf("tab bar shows %v, want two tabs", names)
	}
	if a.count(`[data-testid="empty-state"]`) != 0 {
		t.Error("empty state still shown with two documents open")
	}
}

func TestExpandTreeNodeShowsItsChildren(t *testing.T) {
	a := launch(t)
	a.openFixtures("multipage.pdf")

	var target struct {
		Found bool    `json:"found"`
		X     float64 `json:"x"`
		Y     float64 `json:"y"`
		ID    string  `json:"id"`
	}
	a.mustJS(`
		for (const row of document.querySelectorAll('[data-testid="tree-node"]')) {
			const arrow = row.querySelector('span');
			if (arrow && arrow.textContent.trim() === '>') {
				const r = arrow.getBoundingClientRect();
				return {found: true, x: r.x + r.width / 2, y: r.y + r.height / 2, id: row.getAttribute('data-node-id') || ''};
			}
		}
		return {found: false};`, &target)
	if !target.Found {
		t.Fatal("no collapsed tree row with children is visible")
	}
	before := a.count(`[data-testid="tree-node"]`)
	a.clickAt(target.X, target.Y)
	a.waitFor("the expanded row's children to render", func() bool {
		n, err := a.tryCount(`[data-testid="tree-node"]`)
		return err == nil && n > before
	})
	var arrow string
	a.mustJS(`const row = document.querySelector('[data-testid="tree-node"][data-node-id="`+target.ID+`"]'); return row ? row.querySelector('span').textContent.trim() : '';`, &arrow)
	if arrow != "v" {
		t.Errorf("expanded row arrow = %q, want the open marker", arrow)
	}
}

func TestSignaturesTabShowsTheCertificateChain(t *testing.T) {
	a := launch(t)
	a.openFixtures("signed.pdf")

	a.waitFor("the Signatures tab for a signed document", func() bool { return a.visible(`[data-testid="detail-tab-signatures"]`) })
	a.click(`[data-testid="detail-tab-signatures"]`)
	a.waitFor("the Signatures pane", func() bool { return a.visible(`[data-testid="detail-pane-signatures"]`) })
	a.waitFor("the certificate chain control", func() bool { return a.visible(`[data-testid="signature-cert-chain"]`) })

	a.click(`[data-testid="signature-cert-chain"]`)
	a.waitFor("the certificate chain to expand", func() bool {
		var expanded string
		err := a.js(`const el = document.querySelector('[data-testid="signature-cert-chain"]'); return el ? el.getAttribute('aria-expanded') : '';`, &expanded)
		return err == nil && expanded == "true"
	})
}

func TestSwitchDetailTabs(t *testing.T) {
	a := launch(t)
	a.openFixtures("minimal.pdf")

	for _, view := range []string{"xref", "plaintext"} {
		a.click(`[data-testid="detail-tab-` + view + `"]`)
		a.waitFor("the "+view+" pane", func() bool { return a.visible(`[data-testid="detail-pane-` + view + `"]`) })
	}
	if a.visible(`[data-testid="detail-pane-xref"]`) {
		t.Error("xref pane still visible after switching to another detail tab")
	}
}

func TestSwitchDocuments(t *testing.T) {
	a := launch(t)
	a.openFixtures("minimal.pdf", "multipage.pdf")

	first := a.activeTabName()
	if first == "" {
		t.Fatal("no document tab is active")
	}
	a.click(`[data-testid="tab-list"] [role="tab"][data-state="inactive"]`)
	a.waitFor("the other document to become active", func() bool {
		now := a.activeTabName()
		return now != "" && now != first
	})
	now := a.activeTabName()
	if !strings.Contains(now, "minimal.pdf") && !strings.Contains(now, "multipage.pdf") {
		t.Errorf("active tab after switching = %q, want one of the opened fixtures", now)
	}
}

func TestCompareThroughTheDialogStub(t *testing.T) {
	a := launch(t)
	a.openFixtures("minimal.pdf")

	a.mustCall("call_bound_method", map[string]any{
		"name": "unidoc-pdf-debugger/internal/pdfservice.PDFService.QueueDialogPaths",
		"args": []any{[]string{fixture(t, "multipage.pdf")}},
	})
	a.click(`[data-testid="detail-tab-diff"]`)
	a.waitFor("Compare's Pick file control", func() bool { return a.visible(`[data-testid="diff-pick-file"]`) })
	a.click(`[data-testid="diff-pick-file"]`)
	// The header names the picked file once the diff has loaded.
	a.waitFor("the diff view with multipage.pdf on the right", func() bool {
		q, err := a.query(`[data-testid="diff-right-label"]`)
		return err == nil && len(q.Elements) > 0 && q.Elements[0].Text == "Right: multipage.pdf"
	})
}

func TestDiffHeaderKeepsALongPickedNameOnOneLine(t *testing.T) {
	a := launch(t)
	a.openFixtures("minimal.pdf")

	data, err := os.ReadFile(fixture(t, "multipage.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	long := filepath.Join(t.TempDir(), strings.Repeat("quarterly-report-", 12)+".pdf")
	if err := os.WriteFile(long, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a.mustCall("call_bound_method", map[string]any{
		"name": "unidoc-pdf-debugger/internal/pdfservice.PDFService.QueueDialogPaths",
		"args": []any{[]string{long}},
	})
	a.click(`[data-testid="detail-tab-diff"]`)
	a.waitFor("Compare's Pick file control", func() bool { return a.visible(`[data-testid="diff-pick-file"]`) })
	a.click(`[data-testid="diff-pick-file"]`)
	a.waitFor("the diff header", func() bool { return a.visible(`[data-testid="diff-right-label"]`) })

	a.narrowDetailPanel()

	type headerLayout struct {
		PanelRight float64        `json:"panelRight"`
		CloseRight float64        `json:"closeRight"`
		LabelWidth float64        `json:"labelWidth"`
		TextWidth  float64        `json:"textWidth"`
		Lines      map[string]int `json:"lines"`
	}
	measure := func() (header headerLayout) {
		a.mustJS(`const el = id => document.querySelector('[data-testid="' + id + '"]');
			const lines = id => {
				const range = document.createRange();
				range.selectNodeContents(el(id));
				return new Set(Array.from(range.getClientRects()).map(r => Math.round(r.top))).size;
			};
			const label = el('diff-right-label');
			return {
				panelRight: Math.min(el('diff-view').getBoundingClientRect().right, window.innerWidth),
				closeRight: el('diff-close').getBoundingClientRect().right,
				labelWidth: label.clientWidth,
				textWidth: label.scrollWidth,
				lines: Object.fromEntries(['diff-prev-change', 'diff-next-change', 'diff-close', 'diff-right-label'].map(id => [id, lines(id)])),
			};`, &header)
		return header
	}
	checkButtons := func(header headerLayout) {
		if header.CloseRight > header.PanelRight {
			t.Errorf("Close diff ends at %.0fpx, outside the panel, which ends at %.0fpx", header.CloseRight, header.PanelRight)
		}
		for id, n := range header.Lines {
			if n != 1 {
				t.Errorf("%s text takes %d lines, want 1", id, n)
			}
		}
	}

	header := measure()
	checkButtons(header)
	if header.LabelWidth <= 0 || header.LabelWidth >= header.TextWidth {
		t.Errorf("right label is %.0fpx wide for %.0fpx of text, want it visible and cut", header.LabelWidth, header.TextWidth)
	}

	// A wide tree pane in a small window leaves the panel narrower than any
	// window size does, so the diff view is narrowed directly.
	a.mustJS(`document.querySelector('[data-testid="diff-view"]').style.width = '340px'; return true;`, nil)
	header = measure()
	checkButtons(header)
	if header.LabelWidth < 60 {
		t.Errorf("right label is %.0fpx wide in a 340px panel, want at least 60 so the name and its tooltip stay reachable", header.LabelWidth)
	}
}

func TestPdfcpuBannerDetailsNavigatesToTheFatalObject(t *testing.T) {
	a := launch(t)
	a.openFixtures("structure-broken.pdf")

	a.waitFor("the pdfcpu banner", func() bool { return a.visible(`[data-testid="pdfcpu-banner"]`) })
	var text string
	a.mustJS(`const el = document.querySelector('[data-testid="pdfcpu-banner"] [data-testid="error-banner-message"]'); return el ? el.textContent : '';`, &text)
	if !strings.HasPrefix(text, "pdfcpu rejects this file:") {
		t.Fatalf("pdfcpu banner text = %q, want it to start with %q", text, "pdfcpu rejects this file:")
	}

	a.click(`[data-testid="pdfcpu-banner"] [data-testid="error-banner-action"]`)
	a.waitFor("the Validate pane", func() bool { return a.visible(`[data-testid="detail-pane-validate"]`) })
	var profile string
	a.mustJS(`const el = document.querySelector('[data-testid="validate-profile"]'); return el ? el.value : '';`, &profile)
	if profile != "pdfcpu" {
		t.Fatalf("Validate profile after Details = %q, want pdfcpu", profile)
	}
	a.waitFor("the fatal pdfcpu problem", func() bool {
		var found bool
		err := a.js(`return Array.from(document.querySelectorAll('[data-testid="validate-group-error"] [data-testid="validate-problem"]')).some(r => r.textContent.includes('12 0 R'));`, &found)
		return err == nil && found
	})

	a.clickFound("the fatal pdfcpu problem", `Array.from(document.querySelectorAll('[data-testid="validate-group-error"] [data-testid="validate-problem"]')).find(r => r.textContent.includes('12 0 R'))`)
	a.waitFor("object 12 selected in the tree", func() bool {
		var id string
		err := a.js(`const el = document.querySelector('[role="treeitem"][aria-selected="true"] [data-testid="tree-node"]'); return el ? el.getAttribute('data-node-id') : '';`, &id)
		// Tree node ids are paths from the root; the last segment is the object.
		return err == nil && (id == "obj:0:12" || strings.HasSuffix(id, ">obj:0:12"))
	})
}

func TestValidateUAFindingSelectsTheAnnotation(t *testing.T) {
	a := launch(t)
	a.openFixtures("ua-structural-objr-wrong-element.pdf")

	a.runValidateProfile("pdfua-1-structural")
	const finding = `Array.from(document.querySelectorAll('[data-testid="validate-group-error"] [data-testid="validate-problem"]')).find(r => r.textContent.includes('Annot/Link 13 0 R, named by an OBJR of structure element 14 0 R'))`
	a.waitFor("the objr-struct-parent error", func() bool {
		var found bool
		err := a.js(`return !!`+finding+`;`, &found)
		return err == nil && found
	})
	var text string
	a.mustJS(`const r = `+finding+`; return r ? r.textContent : '';`, &text)
	for _, want := range []string{"ParentTree key 1 names 11 0 R, not 14 0 R", "ISO 32000-1:2008, 14.7.4.3, 14.7.4.4"} {
		if !strings.Contains(text, want) {
			t.Errorf("finding text %q does not contain %q", text, want)
		}
	}

	a.clickFound("the objr-struct-parent error", finding)
	a.waitFor("the annotation 13 0 R selected in the tree", func() bool {
		var id string
		err := a.js(`const el = document.querySelector('[role="treeitem"][aria-selected="true"] [data-testid="tree-node"]'); return el ? el.getAttribute('data-node-id') : '';`, &id)
		return err == nil && (id == "obj:0:13" || strings.HasSuffix(id, ">obj:0:13"))
	})
}

func TestValidateUA2FindingSelectsTheStructureElement(t *testing.T) {
	a := launch(t)
	a.openFixtures("ua2-structural-same-namespace-mapping.pdf")

	a.runValidateProfile("pdfua-2-structural")
	const finding = `Array.from(document.querySelectorAll('[data-testid="validate-group-error"] [data-testid="validate-problem"]')).find(r => r.textContent.includes('is role mapped to /Bar in the same namespace'))`
	a.waitFor("the struct-type-standard error", func() bool {
		var found bool
		err := a.js(`return !!`+finding+`;`, &found)
		return err == nil && found
	})

	a.clickFound("the struct-type-standard error", finding)
	a.waitFor("the structure element 12 0 R selected in the tree", func() bool {
		var id string
		err := a.js(`const el = document.querySelector('[role="treeitem"][aria-selected="true"] [data-testid="tree-node"]'); return el ? el.getAttribute('data-node-id') : '';`, &id)
		return err == nil && (id == "obj:0:12" || strings.HasSuffix(id, ">obj:0:12"))
	})
}

func TestValidateRuleListIsReadableInANarrowWindow(t *testing.T) {
	a := launch(t)
	a.openFixtures("ua2-structural-clean.pdf")

	a.runValidateProfile("pdfua-2-structural")
	a.waitFor("the Rules checked control", func() bool { return a.visible(`[data-testid="validate-rules-toggle"]`) })
	a.click(`[data-testid="validate-rules-toggle"]`)
	a.waitFor("the rule list", func() bool { return a.count(`[data-testid="validate-rule"]`) > 0 })
	a.narrowDetailPanel()

	var list struct {
		PanelRight float64 `json:"panelRight"`
		Rules      []struct {
			ID    string  `json:"id"`
			Width float64 `json:"width"`
			Right float64 `json:"right"`
		} `json:"rules"`
	}
	a.mustJS(`return {
		panelRight: document.querySelector('[data-testid="right-panel"]').getBoundingClientRect().right,
		rules: Array.from(document.querySelectorAll('[data-testid="validate-rule"]')).map(row => {
			const r = row.lastElementChild.getBoundingClientRect();
			return {id: row.firstElementChild.textContent, width: r.width, right: r.right};
		}),
	};`, &list)
	if len(list.Rules) != 11 {
		t.Errorf("rule list has %d rows, want 11", len(list.Rules))
	}
	for _, r := range list.Rules {
		if r.Width < 100 || r.Right > list.PanelRight {
			t.Errorf("description of %s is %.0fpx wide and ends at %.0fpx, want at least 100px inside the panel, which ends at %.0fpx", r.ID, r.Width, r.Right, list.PanelRight)
		}
	}
}

func TestOpenEncryptedFileThroughThePasswordDialog(t *testing.T) {
	a := launch(t)
	a.waitFor("the empty state", func() bool { return a.visible(`[data-testid="open-file-button"]`) })

	a.mustCall("call_bound_method", map[string]any{
		"name": "unidoc-pdf-debugger/internal/pdfservice.PDFService.QueueDialogPaths",
		"args": []any{[]string{fixture(t, "encryption/aes-256-r6-user-owner.pdf")}},
	})
	a.click(`[data-testid="open-file-button"]`)

	const field = `[role="dialog"] input[type="password"]`
	const openButton = `Array.from(document.querySelectorAll('[role="dialog"] button')).find(b => b.textContent.trim() === 'Open')`
	a.waitFor("the password dialog", func() bool { return a.visible(field) })
	var title string
	a.mustJS(`const d = document.querySelector('[role="dialog"]'); return d ? d.textContent : '';`, &title)
	if !strings.Contains(title, "aes-256-r6-user-owner.pdf") {
		t.Fatalf("password dialog text = %q, want it to name aes-256-r6-user-owner.pdf", title)
	}

	a.typeInto(field, "nope")
	a.clickFound("the dialog's Open button", openButton)
	a.waitFor("the wrong-password message", func() bool {
		var text string
		err := a.js(`const d = document.querySelector('[role="dialog"]'); return d ? d.textContent : '';`, &text)
		return err == nil && strings.Contains(text, "Wrong password")
	})
	if containsName(a.tabNames(), "aes-256-r6-user-owner.pdf") {
		t.Fatal("a tab opened after a wrong password")
	}

	a.typeInto(field, "userpw")
	a.clickFound("the dialog's Open button", openButton)
	a.waitFor("a document tab for aes-256-r6-user-owner.pdf", func() bool {
		return containsName(a.tabNames(), "aes-256-r6-user-owner.pdf")
	})
	a.waitFor("the password dialog to close", func() bool { return a.count(field) == 0 })
	a.showStructurePanel()
	a.waitFor("the object tree to render", func() bool {
		n, err := a.tryCount(`[data-testid="tree-node"]`)
		return err == nil && n > 0
	})
}

func TestDocumentIssueBannerFollowsTheActiveDocument(t *testing.T) {
	a := launch(t)
	a.openFixtures("page-count-mismatch.pdf")

	a.waitFor("the document issue banner", func() bool { return a.visible(`[data-testid="document-issue-banner"]`) })
	var text string
	a.mustJS(`const el = document.querySelector('[data-testid="document-issue-banner"] [data-testid="error-banner-message"]'); return el ? el.textContent : '';`, &text)
	const want = "page-count-mismatch.pdf: Page tree has 2 page leaves but /Count says 3"
	if text != want {
		t.Fatalf("document issue banner text = %q, want %q", text, want)
	}

	a.openFixtures("minimal.pdf")
	a.waitFor("the banner to go once the clean document is active", func() bool {
		return strings.Contains(a.activeTabName(), "minimal.pdf") && a.count(`[data-testid="document-issue-banner"]`) == 0
	})
}

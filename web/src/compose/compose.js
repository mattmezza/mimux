// Attachment-hint keywords (English + Italian). Mirrors mail.attachWords in
// internal/mail/attachhint.go — keep the two in sync.
const attachKeywords = /\b(attach|attached|attachment|attachments|attaching|enclosed|allegato|allegati|allegata|allegate|allego)\b/i;

// Remove only complete quote regions, preserving authored text between and
// below them. Unmarked legacy forwards are ambiguous, so retain their text.
function stripQuotedText(text, replyAttribution) {
  const tags = /<!--[^]*?-->|<\/?([a-z][a-z0-9-]*)\b(?:[^>"']|"[^"]*"|'[^']*')*>/gi;
  let depth = 0, start = 0, kept = 0, unquoted = "";
  for (const tag of text.matchAll(tags)) {
    if (tag[1]?.toLowerCase() !== "blockquote") continue;
    if (tag[0].startsWith("</")) {
      if (!depth) continue;
      if (--depth === 0) {
        unquoted += text.slice(kept, start) + "\n";
        kept = tag.index + tag[0].length;
      }
    } else {
      if (depth === 0) start = tag.index;
      depth++;
    }
  }
  const lines = (unquoted + text.slice(kept)).split(/\r?\n/);
  return lines.filter((line, i) => {
    if (/^[ \t]*>/.test(line)) return false;
    if (/^[ \t]*(?:On .+ wrote:|---------- Forwarded message ----------)[ \t]*$/i.test(line) || replyAttribution?.test(line.trim())) {
      let next = i + 1;
      while (next < lines.length && !lines[next].trim()) next++;
      if (next < lines.length && /^[ \t]*>/.test(lines[next])) return false;
    }
    return true;
  }).join("\n");
}

export function needsReminder(view, hasFiles) {
  if (hasFiles) return false
  const body = stripQuotedText(view.Body, view.ReplyAttributionPattern ? new RegExp(view.ReplyAttributionPattern) : null)
  return attachKeywords.test((view.Subject+' '+body).replace(/<[^>]+>/g, ' '))
}

export function linkURL(value) {
  const url = value.trim()
  if (!/^(https?:\/\/|mailto:).+/i.test(url) || /\s/.test(url)) return ''
  try {new URL(url); return url} catch {return ''}
}

export function pasteLink(e) {
  const editor = e.target.closest?.("#compose-wysiwyg, textarea[data-md-write]");
  const clipboard = e.clipboardData;
  if (!editor || e.defaultPrevented || !clipboard || clipboard.files.length) return;

  const url = linkURL(clipboard.getData("text/plain"))
  if (!url) return

  if (editor.id === "compose-wysiwyg") {
    const selection = window.getSelection();
    if (selection?.rangeCount !== 1) return;
    const range = selection.getRangeAt(0);
    if (!editor.contains(range.commonAncestorContainer) || !range.toString().trim()) return;
    if (document.execCommand("createLink", false, url)) e.preventDefault();
    return;
  }

  const { selectionStart, selectionEnd } = editor;
  const text = editor.value.slice(selectionStart, selectionEnd);
  if (!text.trim()) return;
  const label = text.replace(/[\\[\]]/g, "\\$&");
  const destination = url.replace(/[\\()]/g, "\\$&").replace(/&(?=[#a-z0-9]+;)/gi, "&amp;");
  const link = `[${label}](${destination})`;
  e.preventDefault();
  // Use a native edit so the paste stays in the browser's undo history.
  if (!document.execCommand("insertText", false, link)) {
    editor.setRangeText(link, selectionStart, selectionEnd, "end");
    editor.dispatchEvent(new Event("input", { bubbles: true }));
  }
}

import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {attachmentName, attachmentPreviewType, composeIsModal, composeShortcut, finishFilename, linkURL, needsReminder, pasteLink, signatureBlock, withoutTextSignature} from '../src/compose/compose.js'

const quotes = JSON.parse(readFileSync(new URL('../../internal/mail/testdata/attachment_hint_quotes.json',import.meta.url)))
for (const {name, text, want} of quotes) {
  test('Attachment hint '+name, () => assert.equal(needsReminder({Subject:'',Body:text}),want))
}

test('Include the subject and ignore selected attachments and custom quoted text', () => {
  const msg = {Subject:'Attached report',Body:'Attached by Alice:\n\n> See attached', ReplyAttributionPattern:'^Attached by .+:$'}
  assert.equal(needsReminder(msg),true)
  assert.equal(needsReminder(msg,true),false)
  assert.equal(needsReminder({...msg,Subject:''}),false)
  assert.equal(needsReminder({...msg,Subject:'',Body:'Attached by Alice:\nInvoice'}),true)
})

test('Only link plain web or mail URLs on paste', () => {
  for (const url of ['mailto:a+b@example.org','https://example.test/a_(b)','http://localhost:9000']) assert.equal(linkURL(' '+url+' '),url)
  for (const url of ['javascript:alert(1)','https://','one two','https://host/two words']) assert.equal(linkURL(url),'')
})

test('A desktop popup leaves the workspace interactive unless another dialog is above it', () => {
  assert.equal(composeIsModal('popup',false,false),false)
  assert.equal(composeIsModal('popup',true,false),true)
  assert.equal(composeIsModal('popup',false,true),true)
  assert.equal(composeIsModal('modal',false,false),true)
  assert.equal(composeIsModal('fullscreen',false,false),true)
})

test('Attachment rename commits on Enter without submitting the message', () => {
  const actions = []
  const event = {key:'Enter',preventDefault:() => actions.push('prevent'),
    stopPropagation:() => actions.push('stop'),currentTarget:{blur:() => actions.push('blur')}}
  finishFilename({...event,isComposing:true})
  assert.deepEqual(actions,[])
  finishFilename(event)
  assert.deepEqual(actions,['prevent','stop','blur'])
  assert.equal(attachmentName(' edited.txt ','mail.txt'),'edited.txt')
  assert.equal(attachmentName('  ','mail.txt'),'mail.txt')
})

test('Send shortcut applies in the body and save applies throughout the composer', () => {
  const controlEnter = {key:'Enter',ctrlKey:true}
  assert.equal(composeShortcut(controlEnter,false),'')
  assert.equal(composeShortcut(controlEnter,true),'send')
  assert.equal(composeShortcut({key:'Enter',metaKey:true},true),'send')
  assert.equal(composeShortcut({...controlEnter,repeat:true},true),'')
  assert.equal(composeShortcut({...controlEnter,isComposing:true},true),'')
  assert.equal(composeShortcut({key:'s',metaKey:true},false),'save')
})

test('Signature replacement preserves the body, even if the same text occurs earlier', () => {
  const block = signatureBlock('plain','Ada')
  const content = `Body with an example signature:${block}\n\n> Quoted reply`
  assert.equal(withoutTextSignature(content+block,block),content)
  assert.equal(withoutTextSignature(content,'\n\n-- \nA different signature'),content)
  assert.equal(signatureBlock('html','<strong>Ada</strong>'),'<div data-compose-signature><strong>Ada</strong></div>')
})

test('Saved attachments retain previews for recognized MIME types and extensions', () => {
  assert.equal(attachmentPreviewType('image/jpeg','photo.txt'),'image')
  assert.equal(attachmentPreviewType('application/octet-stream','REPORT.PDF'),'pdf')
  assert.equal(attachmentPreviewType('text/plain; charset=utf-8','notes'),'text')
  assert.equal(attachmentPreviewType('application/zip','archive.zip'),'')
})

function clipboardEvent(editor,selection,values = {}) {
  let prevented = false
  return {
    target:{closest:() => editor},clipboardData:{files:values.files || [],getData:() => selection},
    preventDefault:() => prevented = true,get defaultPrevented(){return prevented},
  }
}

test('Paste over a rich-text selection creates a link without replacing its text', () => {
  const oldWindow = globalThis.window, oldDocument = globalThis.document
  const content = {}, calls = []
  const editor = {id:'compose-wysiwyg',contains:node => node === content}
  const selection = {rangeCount:1,getRangeAt:() => ({commonAncestorContainer:content,toString:() => 'Reference'})}
  globalThis.window = {getSelection:() => selection}
  globalThis.document = {execCommand:(...args) => {calls.push(args);return true}}
  try {
    const event = clipboardEvent(editor,'https://example.test/a_(b)')
    pasteLink(event)
    assert.deepEqual(calls,[['createLink',false,'https://example.test/a_(b)']])
    assert.equal(event.defaultPrevented,true)
    const upload = clipboardEvent(editor,'https://example.test/file',{files:[{}]})
    pasteLink(upload)
    assert.equal(upload.defaultPrevented,false)
    assert.equal(calls.length,1)
  } finally {globalThis.window=oldWindow;globalThis.document=oldDocument}
})

test('Markdown link paste escapes the selection and URL and supports native undo', () => {
  const oldDocument = globalThis.document, calls = []
  const editor = {value:'[Document]',selectionStart:0,selectionEnd:10}
  globalThis.document = {execCommand:(...args) => {calls.push(args);return true}}
  try {
    const event = clipboardEvent(editor,'https://example.test/a_(b)?q=&amp;')
    pasteLink(event)
    assert.equal(event.defaultPrevented,true)
    assert.deepEqual(calls,[['insertText',false,'[\\[Document\\]](https://example.test/a_\\(b\\)?q=&amp;amp;)']])
    editor.selectionEnd = editor.selectionStart
    const unselected = clipboardEvent(editor,'https://example.test')
    pasteLink(unselected)
    assert.equal(unselected.defaultPrevented,false)
  } finally {globalThis.document=oldDocument}
})

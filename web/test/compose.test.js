import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {needsReminder, linkURL} from '../src/compose/compose.js'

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

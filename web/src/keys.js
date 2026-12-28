import {compose, navigate} from './api.js'

const destinations = {
  goto_calendar:'/calendar', goto_contacts:'/people', goto_unified:'/?f=u',
  goto_drafts:'/drafts', goto_starred:'/search?q=is%3Astarred',
  new_calendar_event:'/calendar/events/new', new_contact:'/people/new',
}

export function shortcutHandler(getApp, help) {
  let prefix = '', until = 0
  return event => {
    if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey ||
        event.target.closest?.('input,textarea,select,[contenteditable],dialog') || document.querySelector('dialog:modal')) return
    const {Keybindings,Sidebar} = getApp()
    const key = event.key === ' ' ? 'Space' : event.key
    const sequence = performance.now() < until && prefix ? prefix+' '+key : key
    prefix = ''
    const action = Object.keys(Keybindings).find(id => Keybindings[id] === sequence)
    if (action === 'compose') compose()
    else if (action === 'help') help()
    else if (destinations[action]) navigate(destinations[action])
    else if (action?.startsWith('goto_account_') || action === 'goto_inbox' || action === 'goto_sent') {
      const folder = new URLSearchParams(location.search).get('f')
      const account = action.startsWith('goto_account_') ? Sidebar[Number(action.at(-1))-1]
        : Sidebar.find(a => a.Folders?.some(f => f.ID === folder)) || Sidebar[0]
      const target = account?.Folders?.find(f => f.SpecialUse === (action === 'goto_sent' ? 'sent' : 'inbox'))
      if (target) navigate('/?f='+target.ID)
      else if (action === 'goto_inbox') navigate('/')
    } else if (Object.values(Keybindings).some(v => v.startsWith(key+' '))) {
      prefix = key
      until = performance.now()+1200
    } else return
    event.preventDefault()
  }
}

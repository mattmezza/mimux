<script>
  import { api } from '../api.js'
  import Field from './Field.svelte'
  import { button, card, options } from './ui.js'

  let { data } = $props()
  let cfg = $derived(data.AppConfig)
  let models = $state({})
  let efforts = $state({})
  let checks = $state({})
  let requestID = 0
  let features = [
    ['', 'Default model', 'AIModel', 'AIReasoningEffort'],
    ['compose_', 'AI drafting', 'AIComposeModel', 'AIComposeReasoningEffort'],
    ['options_', 'Reply options', 'AIOptionsModel', 'AIOptionsReasoningEffort'],
    ['refine_', 'Rewrite and refine', 'AIRefineModel', 'AIRefineReasoningEffort'],
    ['summarize_', 'Message summaries', 'AISummarizeModel', 'AISummarizeReasoningEffort'],
    ['thread_summary_', 'Thread summaries', 'AIThreadSummarizeModel', 'AIThreadSummarizeReasoningEffort'],
  ]
  $effect(() => {
    models = Object.fromEntries(features.map(([id, , key]) => [id, cfg[key]]))
    efforts = Object.fromEntries(features.map(([id, , , key]) => [id, cfg[key]]))
    checks = {}
  })

  function editModel(id, value) {
    models[id] = value
    delete checks[id]
    if (!id) {
      for (const [feature] of features) {
        if (!models[feature]?.trim()) delete checks[feature]
      }
    }
  }

  async function checkModel(id) {
    const model = models[id]?.trim() || models['']?.trim()
    const token = ++requestID
    if (!model) {
      checks[id] = { note: 'Set a model first.' }
      return
    }
    checks[id] = { token, note: 'Checking…' }
    try {
      const result = await api('/ai/model-reasoning?' + new URLSearchParams({ model }))
      if (checks[id]?.token !== token) return
      if (!result.found) checks[id] = { note: 'Reasoning support is unavailable for this model.' }
      else if (!result.supports_reasoning) checks[id] = { disabled: true, note: 'This model does not offer reasoning settings.' }
      else {
        const defaultEffort = result.default_enabled ? result.default_effort || 'on' : 'off'
        checks[id] = {
          allowed: result.supported_efforts,
          mandatory: result.mandatory,
          note: 'Model default: ' + defaultEffort + (result.mandatory ? ' · Always reasons' : ''),
        }
      }
    } catch (error) {
      if (checks[id]?.token === token) checks[id] = { note: error.message }
    }
  }

  function choices(id, check, effort) {
    const supported = data.Efforts.filter((item) => (!check?.allowed?.length || check.allowed.includes(item.ID)) && (!check?.mandatory || item.ID !== 'none'))
    const items = [{ ID: '', Label: id ? 'Use default effort' : 'Use model default' }, ...supported.filter((item) => item.ID)]
    if (effort && !items.some((item) => item.ID === effort)) items.push({ ID: effort, Label: effort + ' (unavailable for this model)' })
    return items
  }
</script>

<section class={card}>
  <h3 class="font-medium">Translation</h3>
  <Field label="Google Translate API key" type="password" name="translate_api_key" autocomplete="new-password"
    placeholder={data.HasTranslateKey ? 'Key saved' : ''} />
  {#if data.HasTranslateKey}<Field label="Remove the saved Translate key" type="checkbox" name="clear_translate_api_key" />{/if}
  <Field label="Translate into" name="translate_target" value={cfg.TranslateTarget} options={data.Languages.map((lang) => ({ ID: lang.Code, Label: lang.Name }))} />
</section>
<section class={card}>
  <h3 class="font-medium">OpenRouter</h3>
  <Field label="OpenRouter API key" type="password" name="ai_openrouter_key" autocomplete="new-password"
    placeholder={data.HasAIKey ? 'Key saved' : ''} />
  {#if data.HasAIKey}<Field label="Remove the saved OpenRouter key" type="checkbox" name="clear_ai_openrouter_key" />{/if}
  <div class="grid gap-3 sm:grid-cols-3">
    <Field label="Tone" name="ai_tone" value={cfg.AITone} options={options([['professional','Professional'],['neutral','Neutral'],['friendly','Friendly'],['casual','Casual']])} />
    <Field label="Length" name="ai_brevity" value={cfg.AIBrevity} options={options([['concise','Concise'],['normal','Normal'],['detailed','Detailed']])} />
    <Field label="Language" name="ai_language" value={cfg.AILanguage} options={options([['auto','Match the message'],['English','Always English'],['Italian','Always Italian']])} />
  </div>
</section>
{#each features as [id, label]}
  {let check = $derived(checks[id])}
  <section class={card}>
    <h3 class="font-medium">{label}</h3>
    {#if id === 'thread_summary_'}
      <Field label="Enable thread summaries" type="checkbox" name="ai_thread_summary_enabled" value={cfg.AIThreadSummaryEnabled} />
    {/if}
    <div class="grid gap-3 sm:grid-cols-2">
      <Field label="Model ID" name={'ai_' + id + 'model'} value={models[id]} placeholder={id ? models[''] || 'Use default model' : 'provider/model'}
        oninput={(event) => editModel(id, event.currentTarget.value)} />
      <Field label="Reasoning effort" name={'ai_' + id + 'reasoning'} value={efforts[id]}
        options={choices(id, check, efforts[id])} disabled={check?.disabled} onchange={(e) => efforts[id] = e.currentTarget.value} />
      {#if check?.disabled}<input type="hidden" name={'ai_' + id + 'reasoning'} value={efforts[id] || ''} />{/if}
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <button type="button" class={button} onclick={() => checkModel(id)}>Check model support</button>
      {#if check?.note}<span role="status" class="text-sm text-zinc-400">{check.note}</span>{/if}
    </div>
    {#if id === 'options_'}
      <Field label="Number of reply options" type="number" min="2" max="5" name="ai_reply_options" value={cfg.AIReplyOptions} />
    {:else if id === 'summarize_'}
      <Field label="Summary detail" name="ai_summary_level" value={cfg.AISummaryLevel} options={data.SummaryLevels} />
    {:else if id === 'thread_summary_'}
      <Field label="Summary detail" name="ai_thread_summary_level" value={cfg.AIThreadSummaryLevel} options={data.SummaryLevels} />
    {/if}
  </section>
{/each}

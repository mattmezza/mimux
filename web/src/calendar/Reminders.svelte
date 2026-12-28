<script>
  import { tick } from "svelte";
  import { api, toast } from "../api.js";
  import Icon from "../Icon.svelte";
  import { viewportHeaders } from "./calendar.js";

  let { reminder, csrf, revision, editor = false, onbusy = () => {} } = $props();
  const uid = $props.id();
  const privateForm = uid + "-reminders";
  let model = $state(null);
  let rows = $state([]);
  let inherited = $state(false);
  let problem = $state("");
  let saving = $state(false);
  let rowsElement = $state(null);
  let sequence = 0;
  let section = $state(null);

  function useReminder(value) {
    model = value;
    rows = (value?.Rows ?? []).map((row) => ({ ...row, key: ++sequence }));
    inherited = !!value?.Inherited;
  }

  $effect(() => {
    useReminder(reminder);
    if (reminder?.Open && section) section.open = true;
  });

  function channel(row) {
    return row.Email ? row.Push ? "both" : "email" : row.Push ? "push" : "";
  }

  function valid(row) {
    return Number(row.Days) >= 1 && Number(row.Days) <= model.MaxDays && channel(row) && (!row.Email || row.Account);
  }

  let count = $derived(model?.Action ? model.SavedCount : rows.filter(valid).length);

  async function save(remove = false) {
    await tick();
    if (!model?.Action || saving || (!remove && !inherited && !rows.every(valid))) return;
    saving = true;
    onbusy(true);
    problem = "";
    const data = new URLSearchParams({ csrf_token: csrf, revision: String(revision), reminder_action: remove ? "remove" : "save" });
    if (editor) data.set("reminder_editor", "1");
    if (inherited) data.set("reminder_inherit", "1");
    for (const row of rows) {
      data.append("reminder_account", row.Email ? row.Account : "");
      data.append("reminder_days", row.Days);
      data.append("reminder_channels", channel(row));
    }
    try {
      const result = await api(model.Action, { method: "POST", body: data, headers: viewportHeaders() });
      if (result?.Reminder) {
        model = result.Reminder;
        const saved = model.Rows ?? [];
        // Keep controls mounted during autosave so the active field retains focus.
        if (saved.length === rows.length) rows = rows.map((row, i) => ({ ...saved[i], key: row.key }));
        else useReminder(model);
        if (model.Notice) toast(model.Notice);
      }
    } catch (error) {
      problem = error.data?.Error || error.message;
    } finally {
      saving = false;
      onbusy(false);
    }
  }

  async function add() {
    const used = new Set(rows.map((row) => Number(row.Days)));
    let day = 1;
    while (used.has(day) && day < model.MaxDays) day++;
    rows = [...rows, { key: ++sequence, Days: day, Email: false, Push: false, Account: "" }];
    await tick();
    const input = rowsElement?.lastElementChild?.querySelector("input");
    input?.focus();
    input?.select();
  }

  function remove(key) {
    rows = rows.filter((row) => row.key !== key);
    void save();
  }

  function delivery(state, name) {
    return {
      sent: name + " sent",
      retry: name + " delivery failed. Mimux will try again before the event.",
      failed: name + " delivery failed before the event.",
      uncertain: name + " delivery could not be confirmed.",
    }[state];
  }
</script>

{#if model}
  <details class="calendar-editor-option calendar-reminders" bind:this={section}>
    <summary>
      <span class="calendar-reminder-heading calendar-text-action"><Icon name="bell" class="size-4 shrink-0" /> Reminders</span>
      <span class="calendar-reminder-count">{count} set</span><Icon name="chevron-down" class="size-3" />
    </summary>
    {#if problem}<p class="text-sm text-red-400 mb-2" role="alert">{problem}</p>{/if}
    {#if model.Available}
      {#if !model.Action}<input type="hidden" name="reminder_original" value={model.Original || "[]"} />{/if}
      <fieldset class="calendar-reminder-list" aria-label="Reminders" disabled={saving}>
        {#if model.CanInherit}
          <label class="calendar-check calendar-reminder-inherit"><input type="checkbox" name={model.Action ? undefined : "reminder_inherit"} value="1" bind:checked={inherited} onchange={() => save()} /> Use series reminders</label>
        {/if}
        {#if inherited}
          <ul class="calendar-reminder-inherited space-y-1 text-xs text-zinc-400">
            {#each rows as row}<li><span class="text-zinc-200">{row.Days}d before</span> · {[row.Push ? "Push" : "", row.Email ? row.Address + (row.Unavailable ? " (unavailable)" : "") : ""].filter(Boolean).join(" + ")}</li>
            {:else}<li>No reminders set for this series.</li>{/each}
          </ul>
        {:else}
          <div class="calendar-reminder-custom">
            <div class="calendar-reminder-rows" bind:this={rowsElement}>
              {#each rows as row (row.key)}
                <div class="calendar-reminder-item">
                  <div class="calendar-reminder-row">
                    <label class="calendar-reminder-lead">
                      <span class="sr-only">Days before event</span>
                      <input class="workspace-field" type="number" name={model.Action ? undefined : "reminder_days"} form={model.Action ? privateForm : undefined} inputmode="numeric" min="1" max={model.MaxDays} value={row.Days} required
                        oninput={(event) => row.Days = event.currentTarget.value} onchange={() => save()} />
                      <span>{Number(row.Days) === 1 ? "day before" : "days before"}</span>
                    </label>
                    <fieldset class="calendar-delivery-options">
                      <legend class="sr-only">Reminder delivery</legend>
                      <label><input type="checkbox" data-delivery-email bind:checked={row.Email} disabled={!row.Email && !model.Mailboxes?.length} onchange={() => save()} /> Email</label>
                      <label><input type="checkbox" data-delivery-push bind:checked={row.Push} onchange={() => save()} /> Push</label>
                    </fieldset>
                    {#if !model.Action}<input type="hidden" name="reminder_channels" value={channel(row)} />{/if}
                    <label class="calendar-reminder-address">
                      <span class="sr-only">Send reminder to</span>
                      <select class="workspace-field" name={model.Action ? undefined : "reminder_account"} form={model.Action ? privateForm : undefined} bind:value={row.Account} required={row.Email} onchange={() => save()}>
                        <option value="">{row.Unavailable ? row.Address + " (unavailable)" : "Choose an address"}</option>
                        {#each model.Mailboxes ?? [] as mailbox}<option value={mailbox.Account}>{mailbox.Address}</option>{/each}
                      </select>
                    </label>
                    <button type="button" class="calendar-reminder-remove calendar-control" aria-label="Remove reminder" title="Remove reminder" onclick={() => remove(row.key)}><Icon name="x-mark" class="size-4" /></button>
                  </div>
                  {#if !channel(row)}<p class="text-xs text-zinc-400">Choose Email, Push, or both.</p>{/if}
                  {#if row.EmailDelivery}<p class="text-xs text-zinc-400">{delivery(row.EmailDelivery, "Email")}</p>{/if}
                  {#if row.PushDelivery}<p class="text-xs text-zinc-400">{delivery(row.PushDelivery, "Push")}</p>{/if}
                </div>
              {/each}
            </div>
            <button type="button" class="calendar-reminder-add calendar-text-action" disabled={rows.length >= model.MaxRows} onclick={add}><Icon name="plus" class="size-4" /> Add reminder</button>
          </div>
        {/if}
        {#if !model.PushReady && rows.some((row) => row.Push)}
          <p class="text-xs text-zinc-400">Enable Web Push on a device in <a class="calendar-text-action underline" href="/settings/notifications">Notification settings</a>.</p>
        {/if}
      </fieldset>
    {:else if rows.length && model.Action}
      <button type="button" class="calendar-control" disabled={saving} onclick={() => save(true)}>Remove reminders</button>
    {/if}
  </details>
{/if}

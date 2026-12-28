<script>
  import sprite from '../static/icons/heroicons.svg?url'
  let {name, class:classes='size-4', ...attrs} = $props()
</script>
<svg aria-hidden="true" class={classes} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" {...attrs}><use href={sprite+'#'+name}/></svg>

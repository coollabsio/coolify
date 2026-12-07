<script>
  // The <x-experimental-badge> component, rendered once by layouts/base.blade.php.
  const badge = document.querySelector('template[data-experimental-badge]')?.innerHTML.trim() ?? '';
</script>

{@html badge}

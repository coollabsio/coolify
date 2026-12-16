<script lang="ts">
    // @csrf. The forms post natively to the Fortify routes, like the Blade views. layouts/base.blade.php
    // writes the token of this page load into <meta name="csrf-token">.
    const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
</script>

<input type="hidden" name="_token" value={token} autocomplete="off">

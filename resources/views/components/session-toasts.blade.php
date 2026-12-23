{{-- The `error` and `success` messages that a redirect put into the session (for example, the callback of a Git
     provider), as toasts. Use it inside a Livewire view. A message can hold text of a remote server and a toast
     renders HTML, so it is escaped. --}}
@foreach (['error', 'success'] as $type)
    @if (is_string(session($type)) && session($type) !== '')
        <span x-data x-init="$wire.dispatch('{{ $type }}', @js(e(session($type))))"></span>
    @endif
@endforeach

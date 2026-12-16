<x-emails.layout>
Database backup for {{ $name }} @if($database_name)(db:{{ $database_name }})@endif with frequency of {{ $frequency }} succeeded locally but failed to upload to the backup storage.

@isset($trigger)
Trigger: {{ $trigger }}
@endisset

@isset($s3_error)
Storage Error: {{ $s3_error }}
@endisset

@if($s3_storage_url)
Check Storage Configuration: {{ $s3_storage_url }}
@endif
</x-emails.layout>

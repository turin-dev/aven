{{-- Cause codes of one report; "none" means the installer recognised no cause. --}}
<span class="badges">
    @foreach (explode(' ', $causes) as $cause)
        <span @class(['badge', 'plain' => in_array($cause, ['none', 'unknown'], true)])>{{ ['none' => '미분류', 'unknown' => '알 수 없음'][$cause] ?? $cause }}</span>
    @endforeach
</span>

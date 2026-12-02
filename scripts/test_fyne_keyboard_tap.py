"""Run keyboard and scrolling gesture regressions against the actual mobile driver."""
from pathlib import Path
import subprocess

ROOT=Path(__file__).resolve().parents[1]
local=ROOT/'apps/android/app/build/generated/fyne-mobile-v2.8.2'
modfile=ROOT/'apps/android/app/build/generated/android.mod'
test=local/'internal/driver/mobile/fncpn_keyboard_tap_test.go'
if not modfile.exists():raise SystemExit('Prepare the Android build first')
test.write_text((ROOT/'scripts/fyne/keyboard_tap_test.go.in').read_text())
scroll_test=local/'internal/driver/mobile/fncpn_scroll_choice_test.go'
scroll_test.write_text((ROOT/'scripts/fyne/scroll_choice_test.go.in').read_text())
momentum_test=local/'internal/driver/mobile/fncpn_scroll_momentum_test.go'
momentum_test.write_text((ROOT/'scripts/fyne/scroll_momentum_test.go.in').read_text())
try:
    subprocess.run(['go','test','-race','-modfile',str(modfile),'-tags','ci',
                    'fyne.io/fyne/v2/internal/driver/mobile','-run','^TestFnCPN(Keyboard|ScrollableChoice)','-count=1','-timeout=60s'],cwd=ROOT/'apps/shared/fyne',check=True)
finally:
    test.unlink(missing_ok=True)
    scroll_test.unlink(missing_ok=True)
    momentum_test.unlink(missing_ok=True)

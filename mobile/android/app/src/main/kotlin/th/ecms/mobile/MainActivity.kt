package th.ecms.mobile

import android.os.SystemClock
import android.provider.Settings
import io.flutter.embedding.android.FlutterFragmentActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel

// local_auth ต้องใช้ FragmentActivity
class MainActivity : FlutterFragmentActivity() {
    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "th.ecms.mobile/clock").setMethodCallHandler { call, result ->
            if (call.method == "uptime") {
                // elapsedRealtime นับรวมช่วงเครื่องหลับ และไม่เปลี่ยนเมื่อผู้ใช้ตั้งเวลาใหม่
                result.success(
                    mapOf(
                        "elapsedMs" to SystemClock.elapsedRealtime(),
                        "bootId" to Settings.Global.getInt(contentResolver, Settings.Global.BOOT_COUNT, 0).toString(),
                    ),
                )
            } else {
                result.notImplemented()
            }
        }
    }
}

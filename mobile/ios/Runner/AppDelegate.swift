import Flutter
import UIKit

@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    guard let registrar = engineBridge.pluginRegistry.registrar(forPlugin: "EcmsClock") else { return }
    let channel = FlutterMethodChannel(name: "th.ecms.mobile/clock", binaryMessenger: registrar.messenger())
    channel.setMethodCallHandler { call, result in
      guard call.method == "uptime" else { return result(FlutterMethodNotImplemented) }
      // CLOCK_MONOTONIC_RAW บน iOS นับรวมช่วงเครื่องหลับ และไม่เปลี่ยนเมื่อผู้ใช้ตั้งเวลาใหม่
      let elapsedMs = Int64(clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW) / 1_000_000)
      result(["elapsedMs": elapsedMs, "bootId": Self.bootId()])
    }
  }

  private static func bootId() -> String {
    var size = 0
    guard sysctlbyname("kern.bootsessionuuid", nil, &size, nil, 0) == 0, size > 0 else { return "" }
    var value = [CChar](repeating: 0, count: size)
    guard sysctlbyname("kern.bootsessionuuid", &value, &size, nil, 0) == 0 else { return "" }
    return String(cString: value)
  }
}

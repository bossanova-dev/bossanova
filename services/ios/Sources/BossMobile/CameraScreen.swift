import AVFoundation
import SwiftUI
import UIKit

/// The system camera, for one photo to send to an agent.
struct CameraScreen: UIViewControllerRepresentable {
  /// Given the photo as a file, once the person keeps it.
  let took: (URL) -> Void
  @Environment(\.dismiss) private var dismiss

  struct Failure: Error {
    let words: String
  }

  /// Asks to use the camera the first time, and says what to do where it cannot be used.
  static func ready() async throws(Failure) {
    guard UIImagePickerController.isSourceTypeAvailable(.camera) else { throw Failure(words: "This device has no camera to use.") }
    guard await AVCaptureDevice.requestAccess(for: .video) else {
      throw Failure(words: "Bossanova can’t use the camera. Allow it in Settings → Apps → Bossanova.")
    }
  }

  func makeUIViewController(context: Context) -> UIImagePickerController {
    let camera = UIImagePickerController()
    camera.sourceType = .camera
    camera.delegate = context.coordinator
    return camera
  }

  func updateUIViewController(_ camera: UIImagePickerController, context: Context) {}

  func makeCoordinator() -> Coordinator { Coordinator(took: took, dismiss: { dismiss() }) }

  final class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
    let took: (URL) -> Void
    let dismiss: () -> Void

    init(took: @escaping (URL) -> Void, dismiss: @escaping () -> Void) {
      (self.took, self.dismiss) = (took, dismiss)
    }

    func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
      if let photo = info[.originalImage] as? UIImage, let file = Self.file(of: photo) { took(file) }
      dismiss()
    }

    func imagePickerControllerDidCancel(_ picker: UIImagePickerController) { dismiss() }

    /// Named by the time it was taken, so two photos in one message can be told apart.
    static func file(of photo: UIImage) -> URL? {
      let time = Date.now.formatted(.verbatim("\(year: .defaultDigits)-\(month: .twoDigits)-\(day: .twoDigits) \(hour: .twoDigits(clock: .twentyFourHour, hourCycle: .zeroBased)).\(minute: .twoDigits).\(second: .twoDigits)", timeZone: .current, calendar: .init(identifier: .gregorian)))
      return photo.jpegData(compressionQuality: 0.85).flatMap { PickedFile.keep($0, named: "Photo \(time).jpg") }
    }
  }
}

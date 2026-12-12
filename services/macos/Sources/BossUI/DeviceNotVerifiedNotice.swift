import BossClient
import BossCore
import SwiftUI

public struct DeviceNotVerifiedNotice: View {
  let model: AppModel
  let session: Session?
  let webPath: String?
  @Environment(\.openSettings) var openSettings

  public init(model: AppModel, session: Session? = nil, webPath: String? = nil) {
    self.model = model
    self.session = session
    self.webPath = webPath
  }

  public var isEnrolled: Bool { model.account?.enrolment != nil }

  public var title: String {
    isEnrolled ? "This Mac is enrolled" : "This Mac isn’t enrolled as a device"
  }

  public var message: String {
    if isEnrolled {
      return "This Mac is enrolled. Chats, terminals and transcripts on cloud machines open here in a later update; use the web app until then."
    }
    return BackendError.deviceNotVerified.message
  }

  public var actionTitle: String {
    if isEnrolled {
      return session == nil ? "Open web app" : "Open in browser"
    }
    return "Enrol this Mac…"
  }

  var destination: URL {
    if let session { return KeylessPage.Links(session, model: model).inBrowser }
    if let webPath, !webPath.isEmpty { return model.webURL(webPath) }
    return model.account?.environment?.webURL ?? CloudEnvironment.production.webURL
  }

  func requestEnrolSettings() {
    model.requestedSettingsPage = .security
  }

  public var body: some View {
    VStack(spacing: Scale.sp12) {
      Image(web: isEnrolled ? .check : .key, size: Scale.iconXl)
        .foregroundStyle(isEnrolled ? Color.bossSuccess : Palette.secondary)
        .accessibilityHidden(true)
      Text(title)
        .font(.system(size: Scale.fsRegular, weight: .medium))
        .foregroundStyle(Palette.title)
      Text(message)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.secondary)
        .lineSpacing(Scale.fsSmall * (Scale.lhRelaxed - 1.2))
        .fixedSize(horizontal: false, vertical: true)
        .textSelection(.enabled)
      Button {
        if isEnrolled {
          model.openExternal(destination)
        } else {
          requestEnrolSettings()
          openSettings()
        }
      } label: {
        Image(web: isEnrolled ? .ext : .key, size: Scale.iconMd)
        Text(actionTitle)
      }
      .secondaryButton()
      .padding(.top, Scale.sp4)
    }
    .frame(maxWidth: 420)
    .multilineTextAlignment(.center)
    .padding(Scale.sp24)
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Palette.content)
    .accessibilityElement(children: .contain)
  }
}

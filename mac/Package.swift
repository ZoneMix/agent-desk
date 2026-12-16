// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "AgentDesk",
    platforms: [.macOS(.v14)],
    dependencies: [
        .package(url: "https://github.com/migueldeicaza/SwiftTerm.git", from: "1.99.5"),
    ],
    targets: [
        .executableTarget(
            name: "AgentDesk",
            dependencies: [
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ],
            path: ".",
            exclude: ["Info.plist", "build.sh"],
            sources: [
                "AgentDesk.swift",
                "Browser.swift",
                "BrowserGlue.swift",
                "Diagnostics.swift",
                "Notifications.swift",
                "Picker.swift",
                "TerminalPane.swift",
                "TerminalGlue.swift",
            ]
        ),
    ]
)

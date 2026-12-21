import Foundation

enum ShellStartupCommand {
    static let preferenceKey = "Workspace.shellStartupCommand"

    static func arguments(_ input: String) -> [String]? {
        var arguments: [String] = []
        var argument = ""
        var quote: Character?
        var escaped = false
        var started = false
        for character in input {
            if character == "\0" { return nil }
            if escaped {
                argument.append(character)
                escaped = false
            } else if character == "\\" && quote != "'" {
                escaped = true
                started = true
            } else if let delimiter = quote {
                if character == delimiter { quote = nil }
                else { argument.append(character) }
            } else if character == "'" || character == "\"" {
                quote = character
                started = true
            } else if character.isWhitespace {
                if started {
                    arguments.append(argument)
                    argument = ""
                    started = false
                }
            } else {
                argument.append(character)
                started = true
            }
        }
        guard quote == nil, !escaped else { return nil }
        if started { arguments.append(argument) }
        return arguments.first == "" ? nil : arguments
    }
}

package commentv1

// Parsing directives found in comments to define commands and parameters.
const (
	// DirectiveFlags is the marker for the start of a flags definition block.
	// Example:
	//   Flags:
	//     ...
	DirectiveFlags = "Flags:"

	// DirectiveIsSubcommand is the marker to indicate that a function is a subcommand.
	// Example:
	//   // MyCommand is a subcommand of ParentCommand ...
	DirectiveIsSubcommand = "is a subcommand"

	// DirectiveAliasPrefix is the prefix for defining aliases for a command.
	// Example:
	//   alias: mycmd, cmd
	DirectiveAliasPrefix = "alias:"

	// DirectiveAliasesPrefix is the prefix for defining aliases for a command (plural).
	// Example:
	//   aliases: mycmd, cmd
	DirectiveAliasesPrefix = "aliases:"

	// DirectiveDefaultRoute is the prefix for defining a default route for bare invocation.
	// Example:
	//   default route: help simple
	//   default route: tools docs simple
	DirectiveDefaultRoute = "default route:"

	// DirectiveDefaultCommand is the prefix for defining a default command for bare invocation.
	// Example:
	//   default command: tools docs simple
	DirectiveDefaultCommand = "default command:"

	// DirectiveDefault is the prefix for defining a default route or setting.
	// Example:
	//   default: help simple
	//   default: true
	DirectiveDefault = "default:"

	// DirectiveRequires declares scoped runtime requirements (error guards or typed providers).
	// Example:
	//   Requires: auth.RequireAdmin, session.OpenAdminSession
	DirectiveRequires = "requires"
)

// Prefixes used to identify parameter definitions in comments.
const (
	// PrefixFlag is the prefix for an explicit flag definition.
	// Example:
	//   flag myflag: ...
	PrefixFlag = "flag "

	// PrefixParam is the prefix for an explicit parameter definition.
	// Example:
	//   param myparam: ...
	PrefixParam = "param "
)

// Attributes used in parameter definitions to configure behavior.
const (
	// AttributeRequired indicates that the parameter is mandatory.
	// Usage: (required)
	AttributeRequired = "required"
	// AttributeOptional indicates that the parameter is explicitly optional.
	// Usage: (optional)
	AttributeOptional = "optional"

	// AttributeOptionalValue marks a flag whose value is optional.
	// Usage: (optional value)
	AttributeOptionalValue = "optional value"
	// AttributeLegacyBoolValues enables recognized adjacent boolean literals.
	AttributeLegacyBoolValues = "legacy bool values"

	// AttributeGenerator specifies a generator function for the parameter.
	// Usage: (generator: MyGeneratorFunc)
	AttributeGenerator = "generator"

	// AttributeProvider is an alias for AttributeGenerator.
	// Usage: (provider: MyProviderFunc)
	AttributeProvider = "provider"

	// AttributeInject specifies injection of a shared provider.
	// Usage: (inject: session)
	AttributeInject = "inject"

	// AttributeInitializer specifies an initializer guard for a command.
	AttributeInitializer = "initializer"

	// AttributeInitializers specifies multiple initializer guards.
	AttributeInitializers = "initializers"

	// AttributeRootContext marks a root parameter as constructor supplied.
	// Usage: (root context)
	AttributeRootContext = "root context"

	// AttributeParser specifies a custom parser function for the parameter.
	// Usage: (parser: MyParserFunc) or (parser: "pkg".MyParserFunc)
	AttributeParser = "parser"

	// AttributeDefault specifies the default value for the parameter.
	// Usage: (default: "value")
	AttributeDefault = "default"

	// AttributeInherited indicates that the parameter is inherited from a parent command.
	// Usage: (inherited)
	AttributeInherited = "inherited"

	// AttributeFromParent is an alias for AttributeInherited.
	// Usage: (from parent)
	AttributeFromParent = "from parent"

	// AttributeAlias is used to define flag aliases for a parameter.
	// Usage: (alias: f)
	AttributeAlias = "alias"

	// AttributeAliases is used to define flag aliases for a parameter (plural).
	// Usage: (aliases: f, flag)
	AttributeAliases = "aliases"

	// AttributeAka is an alias for AttributeAliases.
	// Usage: (aka: f)
	AttributeAka = "aka"

	// AttributeUnmatched marks a parameter to receive otherwise-unrecognized argv tokens.
	// Usage: (unmatched)
	AttributeUnmatched = "unmatched"

	// AttributePlus configures bare plus operation for a parameter.
	// Usage: (plus: reset), (plus: zero), (plus: FuncName)
	AttributePlus = "plus"

	// AttributePlusBare is an alias for AttributePlus.
	// Usage: (plus-bare: reset), (plus-bare: FuncName)
	AttributePlusBare = "plus-bare"

	// AttributePlusValue configures assigned plus operation for a parameter.
	// Usage: (plus-value: set), (plus-value: FuncName)
	AttributePlusValue = "plus-value"

	// AttributePlusAssigned is an alias for AttributePlusValue.
	// Usage: (plus-assigned: set), (plus-assigned: FuncName)
	AttributePlusAssigned = "plus-assigned"
)

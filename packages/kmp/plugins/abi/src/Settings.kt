// SPDX-License-Identifier: GPL-3.0-or-later
package org.meshtastic.toolchain.abi

import org.jetbrains.amper.plugins.Configurable

@Configurable
interface Settings {
    /** Where the committed dumps live, relative to the module directory. */
    val apiDir: String get() = "api"

    /** Declarations annotated with any of these, by fully qualified name, stay out of the dumps. */
    val excludedAnnotations: List<String> get() = emptyList()

    /**
     * Classes whose fully qualified name matches any of these stay out of the dumps. `**` matches any run of
     * characters, `*` any run without a dot and `?` one character, as in KGP's `filters.exclude.byNames`:
     * `**.internal.**` drops every class in an `internal` package below another package, and `internal.**` those of
     * a root package named `internal`. The klib dump also drops a top-level function whose qualified name matches.
     */
    val excludedNames: List<String> get() = emptyList()

    /**
     * The check fails only when a committed declaration is gone or changed, so added surface passes without an
     * `updateAbi`: for generated APIs, such as protobuf models, where a new field is routine.
     */
    val additionsAllowed: Boolean get() = false
}

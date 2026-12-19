package org.meshtastic.proto.build

import org.jetbrains.amper.plugins.Configurable

@Configurable
interface Settings {
    /** Generate the Wire models and the field-metadata registry; false for the serializers-only module. */
    val models: Boolean get() = true

    /** Generate the kotlinx.serialization serializers, against the models another module publishes. */
    val serializers: Boolean get() = false

    /**
     * Protobufs version stamped into `FieldMetadataRegistry.protobufsVersion`: "2.8.3" at a release tag,
     * "2.8.3+60.gc850826" past it, empty if unknown. `scripts/set-version.sh` writes it.
     */
    val protobufsVersion: String get() = ""
}

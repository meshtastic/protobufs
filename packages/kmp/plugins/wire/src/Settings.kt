package org.meshtastic.proto.build

import org.jetbrains.amper.plugins.Configurable

@Configurable
interface Settings {
    /** Generate the Wire models and the field-metadata registry; false for the serializers-only module. */
    val models: Boolean get() = true

    /** Generate the kotlinx.serialization serializers, against the models another module publishes. */
    val serializers: Boolean get() = false
}

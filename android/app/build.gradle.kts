plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "app.flick"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.malzu.flick"
        minSdk = 24
        targetSdk = 34
        versionCode = (System.getenv("FLICK_BUILD") ?: "1").toInt()
        versionName = System.getenv("FLICK_VERSION") ?: "1.0.0"
    }

    // A fixed key so new versions install over old ones. Use your own private
    // key (kept out of the repository) before publishing on Google Play.
    signingConfigs {
        create("flick") {
            storeFile = file("../flick.keystore")
            storePassword = "flickflick"
            keyAlias = "flick"
            keyPassword = "flickflick"
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.getByName("flick")
        }
        debug {
            signingConfig = signingConfigs.getByName("flick")
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    kotlinOptions { jvmTarget = "17" }
    lint {
        checkReleaseBuilds = false
        abortOnError = false
    }
}

dependencies {
    implementation(files("libs/flick.aar"))
    implementation("androidx.core:core-ktx:1.13.1")
}

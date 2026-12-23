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
        versionName = System.getenv("FLICK_VERSION") ?: "1.2.0"
    }

    // A fixed, private key, so new versions install over old ones and nobody
    // else can make an update for this app.
    val keyFile = System.getenv("ANDROID_KEY_FILE")
    signingConfigs {
        if (keyFile != null) create("private") {
            storeFile = file(keyFile)
            storePassword = System.getenv("ANDROID_KEY_PASSWORD")
            keyAlias = "app"
            keyPassword = System.getenv("ANDROID_KEY_PASSWORD")
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = if (keyFile != null) signingConfigs.getByName("private") else null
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

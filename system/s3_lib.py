from lib import BaseTest
import uuid
import os

try:
    import boto3

    if 'AWS_SECRET_ACCESS_KEY' in os.environ and 'AWS_ACCESS_KEY_ID' in os.environ and \
       os.environ['AWS_SECRET_ACCESS_KEY'] != "" and os.environ['AWS_ACCESS_KEY_ID'] != "":
        s3_client = boto3.client("s3", region_name="us-east-1")
    else:
        print("S3 tests disabled: AWS creds not found in the environment (AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY)")
        s3_client = None
except ImportError as e:
    print("S3 tests disabled: can't import boto3", e)
    s3_client = None


def list_keys(bucket_name):
    keys = []
    for page in s3_client.get_paginator("list_objects_v2").paginate(Bucket=bucket_name):
        keys.extend(obj["Key"] for obj in page.get("Contents", []))
    return keys


class S3Test(BaseTest):
    """
    BaseTest + support for S3
    """

    s3Overrides = {}
    use_s3_pool = False

    def fixture_available(self):
        return super(S3Test, self).fixture_available() and \
                'AWS_SECRET_ACCESS_KEY' in os.environ and 'AWS_ACCESS_KEY_ID' in os.environ and \
                os.environ['AWS_SECRET_ACCESS_KEY'] != "" and os.environ['AWS_ACCESS_KEY_ID'] != ""

    def prepare(self):
        self.bucket_name = "aptly-sys-test-" + str(uuid.uuid1())
        s3_client.create_bucket(Bucket=self.bucket_name)
        self.bucket_created = True
        self.configOverride = {"S3PublishEndpoints": {
            "test1": {
                "region": "us-east-1",
                "bucket": self.bucket_name,
                "awsAccessKeyID": os.environ["AWS_ACCESS_KEY_ID"],
                "awsSecretAccessKey": os.environ["AWS_SECRET_ACCESS_KEY"]
            }
        }}

        self.configOverride["S3PublishEndpoints"]["test1"].update(**self.s3Overrides)

        if self.use_s3_pool:
            self.configOverride["packagePoolStorage"] = {
                "type": "s3",
                "region": "us-east-1",
                "bucket": self.bucket_name,
                "awsAccessKeyID": os.environ["AWS_ACCESS_KEY_ID"],
                "awsSecretAccessKey": os.environ["AWS_SECRET_ACCESS_KEY"],
            }

        super(S3Test, self).prepare()

    def shutdown(self):
        if getattr(self, "bucket_created", False):
            keys = list_keys(self.bucket_name)
            # delete_objects takes at most 1000 keys per request
            for i in range(0, len(keys), 1000):
                s3_client.delete_objects(Bucket=self.bucket_name,
                                         Delete={"Objects": [{"Key": k} for k in keys[i:i + 1000]]})
            s3_client.delete_bucket(Bucket=self.bucket_name)

        super(S3Test, self).shutdown()

    def check_path(self, path):
        if not hasattr(self, "bucket_contents"):
            self.bucket_contents = list_keys(self.bucket_name)

        if path.startswith("public/"):
            path = path[7:]

        if path in self.bucket_contents:
            return True

        if not path.endswith("/"):
            path = path + "/"

        for item in self.bucket_contents:
            if item.startswith(path):
                return True

        return False

    def check_exists(self, path):
        if not self.check_path(path):
            raise Exception("path %s doesn't exist" % (path, ))

    def check_exists_s3_only(self, path):
        self.check_exists(path)
        BaseTest.check_not_exists(self, path)

    def check_not_exists(self, path):
        if self.check_path(path):
            raise Exception("path %s exists" % (path, ))

    def read_file(self, path, mode=''):
        # We don't support reading as binary here.
        assert not mode

        if path.startswith("public/"):
            path = path[7:]

        return s3_client.get_object(Bucket=self.bucket_name, Key=path)["Body"].read()
